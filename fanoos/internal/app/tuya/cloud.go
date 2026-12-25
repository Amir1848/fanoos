// Package tuya implements one-shot device discovery using the Smart Life
// sharing API, following tuya_sharing's LoginControl and CustomerApi.
package tuya

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
)

const clientID = "HA_3y9q4ak7g4ephrvke"
const loginURL = "https://apigw.iotbing.com/v1.0/m/life/home-assistant/qrcode/tokens"

type session struct {
	Endpoint    string
	Alternative string `json:"end_point"`
	Access      string `json:"access_token"`
	Refresh     string `json:"refresh_token"`
}
type device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Key       string `json:"local_key"`
	Product   string `json:"product_name"`
	ProductID string `json:"product_id"`
	Category  string `json:"category"`
	Online    bool   `json:"online"`
	Home      string `json:"home"`
}
type envelope struct {
	Success bool
	Result  json.RawMessage
}

var client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var invalid = errors.New("invalid Tuya response")

func request(req *http.Request) (envelope, error) {
	var out envelope
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, invalid
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out)
	return out, err
}

func mac(key, data string) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil))
}

// Tuya signs the ordered, nonempty headers followed by the encrypted query.
// Both the MD5 digest and the truncated HMAC are used as ASCII hex.
func (s session) get(ctx context.Context, path, home string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", s.Endpoint+path, nil)
	if err != nil {
		return err
	}
	rid := uuid.NewString()
	key := fmt.Sprintf("%x", md5.Sum([]byte(rid+s.Refresh)))
	block, err := aes.NewCipher([]byte(mac(rid, key)[:16]))
	if err != nil {
		return err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	query := ""
	if home != "" {
		nonce := make([]byte, box.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]string{"homeId": home})
		query = base64.StdEncoding.EncodeToString(box.Seal(nonce, nonce, data, nil))
		req.URL.RawQuery = url.Values{"encdata": {query}}.Encode()
	}
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	req.Header.Set("X-appKey", clientID)
	req.Header.Set("X-requestId", rid)
	req.Header.Set("X-sid", "")
	req.Header.Set("X-time", stamp)
	req.Header.Set("X-token", s.Access)
	signed := "X-appKey=" + clientID + "||X-requestId=" + rid + "||X-time=" + stamp + "||X-token=" + s.Access + query
	req.Header.Set("X-sign", mac(key, signed))
	res, err := request(req)
	if err != nil {
		return err
	}
	var encoded string
	if !res.Success || json.Unmarshal(res.Result, &encoded) != nil {
		return invalid
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	n := box.NonceSize()
	if err != nil || len(data) < n+box.Overhead() {
		return invalid
	}
	plain, err := box.Open(nil, data[:n], data[n:], nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}

func (s session) devices(ctx context.Context) ([]device, error) {
	if s.Endpoint == "" {
		s.Endpoint = s.Alternative
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || s.Access == "" || s.Refresh == "" {
		return nil, invalid
	}
	var homes []struct {
		OwnerID json.Number
		Name    string
	}
	if err = s.get(ctx, "/v1.0/m/life/users/homes", "", &homes); err != nil {
		return nil, err
	}
	devices := []device{}
	for _, h := range homes {
		var rows []device
		if h.OwnerID == "" {
			return nil, invalid
		}
		if err = s.get(ctx, "/v1.0/m/life/ha/home/devices", h.OwnerID.String(), &rows); err != nil {
			return nil, err
		}
		for _, d := range rows {
			d.Home = h.Name
			devices = append(devices, d)
		}
	}
	return devices, nil
}
