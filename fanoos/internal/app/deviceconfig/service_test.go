package deviceconfig

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRelaySettings(t *testing.T) {
	w := WiringDTO{Circuits: []Circuit{{LinkID: 4, KeySet: true}}}
	for _, tc := range []struct {
		ip, key string
		id      int64
		ok      bool
	}{
		{"10.42.0.215", "", 4, true}, {"10.42.0.215", "0123456789abcdef", 4, true},
		{"10.42.0.215", "short", 4, false}, {"127.0.0.1", "", 4, false}, {"10.42.0.215", "", 7, false},
	} {
		if (validate(&w, WiringUpdate{Circuits: []Circuit{{LinkID: tc.id, IP: tc.ip, LocalKey: tc.key}}}) == nil) != tc.ok {
			t.Fatal(tc)
		}
	}
	b, _ := json.Marshal(w)
	if strings.Contains(string(b), "localKey") {
		t.Fatal("installer response exposes key")
	}
	w.Circuits[0].KeySet = false
	if validate(&w, WiringUpdate{Circuits: []Circuit{{LinkID: 4, IP: "10.42.0.215"}}}) == nil {
		t.Fatal("missing initial key")
	}
}
func TestInvalidChip(t *testing.T) {
	r := gin.New()
	RegisterPublicRoutes(r.Group("/api"))
	for chip, status := range map[string]int{"": http.StatusBadRequest, "invalid": http.StatusNotFound} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/device/config?chip="+chip, nil))
		if w.Code != status {
			t.Fatalf("chip %q: got %d", chip, w.Code)
		}
	}
}
