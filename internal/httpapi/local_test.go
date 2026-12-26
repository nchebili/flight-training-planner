package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoopbackAddress(t *testing.T) {
	for _, address := range []string{"127.0.0.1:8080", "localhost:8080", "[::1]:8080"} {
		if !LoopbackAddress(address) {
			t.Errorf("rejected %s", address)
		}
	}
	for _, address := range []string{":8080", "0.0.0.0:8080", "192.168.1.4:8080", "evil.example:8080", "localhost"} {
		if LoopbackAddress(address) {
			t.Errorf("accepted %s", address)
		}
	}
}
func TestLocalOnly(t *testing.T) {
	handler := LocalOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"localhost:8080", "http://localhost:8080", 204},
		{"127.0.0.1:8080", "", 204},
		{"[::1]:8080", "http://[::1]:8080", 204},
		{"example.com:8080", "", 403},
		{"localhost:8080", "https://example.com", 403},
		{"localhost:8080", "http://localhost:9000", 403},
		{"localhost:8080", "null", 403},
	} {
		req := httptest.NewRequest("POST", "/", nil)
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("host=%q origin=%q: got %d want %d", c.host, c.origin, w.Code, c.want)
		}
	}
}
