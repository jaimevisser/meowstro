package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestLocalToken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tok")
	tok, err := LoadLocalToken(p)
	if err != nil || len(tok) < 32 {
		t.Fatal(tok, err)
	}
	again, _ := LoadLocalToken(p)
	if again != tok {
		t.Fatal("token not stable")
	}
	a := New(Config{LocalToken: tok})
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		path, hdr string
		want      int
	}{{"/api/v1/x", "", 401}, {"/api/v1/x", "Bearer nope", 401}, {"/api/v1/x", "Bearer " + tok, 204}, {"/healthz", "", 204}, {"/api/v1/x?token=" + tok, "", 204}} {
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.hdr != "" {
			r.Header.Set("Authorization", tc.hdr)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %q: got %d want %d", tc.path, tc.hdr, w.Code, tc.want)
		}
	}
}
