// Package auth authenticates API requests: a local node token and/or OIDC JWTs (e.g. Authentik).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Config selects the accepted credentials.
type Config struct {
	LocalToken   string // static bearer for the local app (empty = disabled)
	OIDCIssuer   string // e.g. https://authentik.example.net/application/o/meowstro/
	OIDCClientID string // expected audience
	OIDCGroup    string // optional required value in the "groups" claim
}

// Authenticator validates requests.
type Authenticator struct {
	cfg Config
	mu  sync.Mutex
	ver *oidc.IDTokenVerifier
}

func New(cfg Config) *Authenticator { return &Authenticator{cfg: cfg} }

// LoadLocalToken reads or creates the local token file (mode 0600).
func LoadLocalToken(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	return tok, os.WriteFile(path, []byte(tok+"\n"), 0o600)
}

// Token extracts the bearer token from the Authorization header or the ?token= query parameter.
func Token(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return r.URL.Query().Get("token")
}

func (a *Authenticator) verifier(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ver != nil {
		return a.ver, nil
	}
	p, err := oidc.NewProvider(ctx, a.cfg.OIDCIssuer)
	if err != nil {
		return nil, err
	}
	a.ver = p.Verifier(&oidc.Config{ClientID: a.cfg.OIDCClientID})
	return a.ver, nil
}

// Check reports whether the request carries valid credentials.
func (a *Authenticator) Check(r *http.Request) bool {
	tok := Token(r)
	if tok == "" {
		return false
	}
	if a.cfg.LocalToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(a.cfg.LocalToken)) == 1 {
		return true
	}
	if a.cfg.OIDCIssuer != "" {
		v, err := a.verifier(r.Context())
		if err != nil {
			return false
		}
		idt, err := v.Verify(r.Context(), tok)
		if err != nil {
			return false
		}
		if a.cfg.OIDCGroup == "" {
			return true
		}
		var c struct {
			Groups []string `json:"groups"`
		}
		if idt.Claims(&c) != nil {
			return false
		}
		for _, g := range c.Groups {
			if g == a.cfg.OIDCGroup {
				return true
			}
		}
	}
	return false
}

// Middleware rejects unauthenticated requests (except OPTIONS preflights and /healthz).
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/healthz" || a.Check(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="meowstro"`)
		http.Error(w, `{"error":{"code":"unauthorized","message":"missing or invalid token"}}`, http.StatusUnauthorized)
	})
}
