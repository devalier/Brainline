package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyThisComputersPageGetsIn(t *testing.T) {
	h := guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, c := range []struct {
		name, method, host string
		head               map[string]string
		want               int
	}{
		{"own page", "GET", "localhost:4747", nil, 200},
		{"own change", "POST", "127.0.0.1:4747", map[string]string{"X-Brainline": "1", "Origin": "http://127.0.0.1:4747"}, 200},
		{"renamed address", "GET", "evil.example:4747", nil, 403},
		{"other site", "POST", "localhost:4747", map[string]string{"X-Brainline": "1", "Origin": "https://evil.example"}, 403},
		{"form post", "POST", "localhost:4747", nil, 403},
		{"embedded read", "GET", "localhost:4747", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
	} {
		r := httptest.NewRequest(c.method, "/api/state", nil)
		r.Host = c.host
		for k, v := range c.head {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, w.Code, c.want)
		}
	}
}
