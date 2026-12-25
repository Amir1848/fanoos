package tuya

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiscovery(t *testing.T) {
	old := client
	defer func() { client = old }()
	approved := false
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var result string
		switch {
		case r.Method == "POST":
			if r.URL.Query().Get("schema") != "haauthorize" || r.URL.Query().Get("usercode") != "abc" {
				t.Fatal("login query")
			}
			result = `{"success":true,"result":{"qrcode":"scan"}}`
		case strings.HasSuffix(r.URL.Path, "/tokens/scan"):
			result = `{"success":false}`
			if approved {
				result = `{"success":true,"result":{"end_point":"https://cloud.example","access_token":"access","refresh_token":"refresh"}}`
			}
		default:
			rid := r.Header.Get("X-requestId")
			key := fmt.Sprintf("%x", md5.Sum([]byte(rid+"refresh")))
			block, _ := aes.NewCipher([]byte(mac(rid, key)[:16]))
			box, _ := cipher.NewGCM(block)
			enc := r.URL.Query().Get("encdata")
			expected := mac(key, "X-appKey="+clientID+"||X-requestId="+rid+"||X-time="+r.Header.Get("X-time")+"||X-token=access"+enc)
			if r.Header.Get("X-sign") != expected || r.URL.Host != "cloud.example" {
				t.Fatal("bad cloud request")
			}
			data := `[{"ownerId":123,"name":"House"}]`
			if strings.HasSuffix(r.URL.Path, "/devices") {
				raw, err := base64.StdEncoding.DecodeString(enc)
				if err != nil || len(raw) < 12 {
					t.Fatal("missing encrypted query")
				}
				decoded, err := box.Open(nil, raw[:12], raw[12:], nil)
				if err != nil || string(decoded) != `{"homeId":"123"}` {
					t.Fatal("home query")
				}
				data = `[{"id":"lamp","local_key":"test-key","private":"hidden"}]`
			}
			nonce := make([]byte, 12)
			result = fmt.Sprintf(`{"success":true,"result":%q}`, base64.StdEncoding.EncodeToString(box.Seal(nonce, nonce, []byte(data), nil)))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	router := gin.New()
	RegisterRoutes(router.Group("/tuya"))
	check := func(path, body string, status int, want string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/tuya/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		text := w.Body.String()
		if w.Code != status || !strings.Contains(text, want) || strings.Contains(text, "refresh") || strings.Contains(text, "hidden") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %s", w.Code, text)
		}
	}
	check("login", `{}`, 400, "error")
	check("login", `{"code":"abc"}`, 200, "scan")
	const pollBody = `{"code":"abc","token":"scan"}`
	check("devices", pollBody, 202, "pending")
	approved = true
	check("devices", pollBody, 200, "test-key")
}
