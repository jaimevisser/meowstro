package auth

import (
	"net/http"
	"net/http/httptest"
	"os"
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

func TestKindsRateLimitAndRotation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "pairing-key")
	pk, err := LoadSecretFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("pairing key file mode %v", st.Mode())
	}
	a := New(Config{LocalToken: "local-local-local-local-local-local", PairingKey: pk, PairingFile: file})
	var seen Kind
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = KindOf(r.Context()) }))
	call := func(tok, addr string) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = addr
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if call("local-local-local-local-local-local", "1.2.3.4:1") != 200 || seen != KindLocal {
		t.Fatalf("local: %v", seen)
	}
	if call(pk, "1.2.3.4:1") != 200 || seen != KindPairing {
		t.Fatalf("pairing: %v", seen)
	}
	if call("", "1.2.3.4:1") != 401 {
		t.Fatal("missing token must be 401")
	}

	// 10 wrong keys lock the address out, even for the right key; other addresses are unaffected; success resets nothing mid-lock
	for i := 0; i < maxFails; i++ {
		if c := call("wrong", "9.9.9.9:5"); c != 401 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c := call(pk, "9.9.9.9:6"); c != 429 {
		t.Fatalf("locked out: want 429, got %d", c)
	}
	if c := call(pk, "8.8.8.8:1"); c != 200 {
		t.Fatalf("other address: %d", c)
	}

	// rotation invalidates the old key
	nk, err := a.RotatePairingKey()
	if err != nil || nk == pk {
		t.Fatalf("rotate: %v", err)
	}
	if c := call(pk, "7.7.7.7:1"); c != 401 {
		t.Fatalf("old key: %d", c)
	}
	if c := call(nk, "7.7.7.7:1"); c != 200 {
		t.Fatalf("new key: %d", c)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:7777": true, "[::1]:7777": true, "localhost:7777": true, "0.0.0.0:7777": false, ":7777": false, "192.168.1.5:7777": false, "bogus": false} {
		if IsLoopback(addr) != want {
			t.Errorf("IsLoopback(%q) != %v", addr, want)
		}
	}
	if New(Config{}).Enabled() {
		t.Error("no credentials configured must report not enabled")
	}
}
