// Package auth authenticates API requests: a local node token and/or OIDC JWTs (e.g. Authentik).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Config selects the accepted credentials.
type Config struct {
	LocalToken   string // static bearer for the local app (empty = disabled)
	PairingKey   string // bearer other nodes use to pair with this one (empty = disabled)
	PairingFile  string // where the pairing key is stored, so it can be rotated (mode 0600)
	OIDCIssuer   string // e.g. https://authentik.example.net/application/o/meowstro/
	OIDCClientID string // expected audience
	OIDCGroup    string // optional required value in the "groups" claim
}

// Authenticator validates requests.
type Authenticator struct {
	cfg Config
	mu  sync.Mutex
	ver *oidc.IDTokenVerifier
	pk  string // current pairing key (guarded by mu)

	peers  Peers      // SetPeers
	replay *replaySet // nonces of signature v2

	fmu   sync.Mutex
	fails map[string]*failure // failed attempts per client address
}

type failure struct {
	n     int
	since time.Time
}

// Failed-credential limit per client address; after maxFails within failWindow further requests get 429 until the window ends.
const (
	maxFails   = 10
	failWindow = time.Minute
)

// Kind of credential a request carried.
type Kind string

const (
	KindNone    Kind = ""
	KindLocal   Kind = "local"   // the local app's token
	KindPairing Kind = "pairing" // another node, paired with the pairing key
	KindOIDC    Kind = "oidc"    // a human with a JWT from the configured issuer
)

type kindKey struct{}
type subjectKey struct{}

// KindOf is the credential kind the middleware established for r's context.
func KindOf(ctx context.Context) Kind { k, _ := ctx.Value(kindKey{}).(Kind); return k }

// SubjectOf is the subject of the caller: the OIDC "sub" claim ("" for the local token and the pairing key). A
// forwarded request keeps the subject the entry node named.
func SubjectOf(ctx context.Context) string { s, _ := ctx.Value(subjectKey{}).(string); return s }

func New(cfg Config) *Authenticator {
	return &Authenticator{cfg: cfg, pk: cfg.PairingKey, fails: map[string]*failure{}}
}

// Enabled reports whether any credential is configured.
func (a *Authenticator) Enabled() bool {
	return a.cfg.LocalToken != "" || a.PairingKey() != "" || a.cfg.OIDCIssuer != ""
}

// PairingKey is the current pairing key ("" = pairing disabled).
func (a *Authenticator) PairingKey() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pk
}

// RotatePairingKey replaces the pairing key (and its file). Nodes paired with the old key lose access.
func (a *Authenticator) RotatePairingKey() (string, error) {
	k, err := NewSecretFile(a.cfg.PairingFile)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.pk = k
	a.mu.Unlock()
	return k, nil
}

func randomSecret() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// LoadSecretFile reads a secret from path, creating a random one (mode 0600) when missing or too short.
func LoadSecretFile(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	return NewSecretFile(path)
}

// NewSecretFile writes a fresh random secret to path (mode 0600) and returns it.
func NewSecretFile(path string) (string, error) {
	tok, err := randomSecret()
	if err != nil {
		return "", err
	}
	if path == "" {
		return tok, nil
	}
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, os.Chmod(path, 0o600)
}

// LoadLocalToken reads or creates the local token file (mode 0600).
func LoadLocalToken(path string) (string, error) { return LoadSecretFile(path) }

// IsLoopback reports whether a listen address only accepts connections from this machine.
func IsLoopback(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
func (a *Authenticator) Check(r *http.Request) bool { return a.Kind(r) != KindNone }

// Kind classifies the request's credential (KindNone = invalid or missing).
func (a *Authenticator) Kind(r *http.Request) Kind { k, _ := a.classify(r); return k }

// classify is Kind plus the subject of an OIDC token ("" for the other kinds).
func (a *Authenticator) classify(r *http.Request) (Kind, string) {
	tok := Token(r)
	if tok == "" {
		return KindNone, ""
	}
	if a.cfg.LocalToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(a.cfg.LocalToken)) == 1 {
		return KindLocal, ""
	}
	if pk := a.PairingKey(); pk != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(pk)) == 1 {
		return KindPairing, ""
	}
	if sub, ok := a.oidcOK(r, tok); ok {
		return KindOIDC, sub
	}
	return KindNone, ""
}

func (a *Authenticator) oidcOK(r *http.Request, tok string) (string, bool) {
	if a.cfg.OIDCIssuer != "" {
		v, err := a.verifier(r.Context())
		if err != nil {
			return "", false
		}
		idt, err := v.Verify(r.Context(), tok)
		if err != nil {
			return "", false
		}
		if a.cfg.OIDCGroup == "" {
			return idt.Subject, true
		}
		var c struct {
			Groups []string `json:"groups"`
		}
		if idt.Claims(&c) != nil {
			return "", false
		}
		for _, g := range c.Groups {
			if g == a.cfg.OIDCGroup {
				return idt.Subject, true
			}
		}
	}
	return "", false
}

func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// blocked reports whether addr has used up its failed attempts in the current window.
func (a *Authenticator) blocked(addr string) bool {
	a.fmu.Lock()
	defer a.fmu.Unlock()
	f := a.fails[addr]
	if f == nil {
		return false
	}
	if time.Since(f.since) > failWindow {
		delete(a.fails, addr)
		return false
	}
	return f.n >= maxFails
}

func (a *Authenticator) fail(addr string) {
	a.fmu.Lock()
	defer a.fmu.Unlock()
	f := a.fails[addr]
	if f == nil || time.Since(f.since) > failWindow {
		if len(a.fails) > 4096 { // bound memory under a spray from many addresses
			a.fails = map[string]*failure{}
		}
		f = &failure{since: time.Now()}
		a.fails[addr] = f
	}
	f.n++
}

// Middleware rejects unauthenticated requests (except OPTIONS preflights and /healthz). Clients that keep presenting
// wrong credentials are rate limited. The credential kind is stored in the request context (see KindOf).
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		addr := clientAddr(r)
		if a.blocked(addr) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, `{"error":{"code":"rate_limited","message":"too many failed attempts, try again in a minute"}}`, http.StatusTooManyRequests)
			return
		}
		if strings.HasPrefix(r.Header.Get("Authorization"), sigScheme) {
			node, ver, err := a.verifySigned(r, time.Now().UnixMilli())
			if err != nil {
				if err.status == http.StatusUnauthorized {
					a.fail(addr)
					w.Header().Set("WWW-Authenticate", `Meowstro-Sig realm="meowstro"`)
				}
				http.Error(w, `{"error":{"code":"`+err.code+`","message":"signed call refused: `+err.msg+`"}}`, err.status)
				return
			}
			if !peerAllowed(r.URL.Path) {
				http.Error(w, `{"error":{"code":"forbidden","message":"a node key only opens the peer routes"}}`, http.StatusForbidden)
				return
			}
			ctx := context.WithValue(context.WithValue(context.WithValue(r.Context(), kindKey{}, KindPeer), peerKey{}, node), sigVerKey{}, ver)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if k, sub := a.classify(r); k != KindNone {
			if k == KindPairing && !pairingAllowed(r.URL.Path) {
				http.Error(w, `{"error":{"code":"forbidden","message":"the pairing key only introduces a node; peer routes need a registered node key"}}`, http.StatusForbidden)
				return
			}
			ctx := context.WithValue(r.Context(), kindKey{}, k)
			if sub != "" {
				ctx = context.WithValue(ctx, subjectKey{}, sub)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if Token(r) != "" {
			a.fail(addr)
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="meowstro"`)
		http.Error(w, `{"error":{"code":"unauthorized","message":"missing or invalid token"}}`, http.StatusUnauthorized)
	})
}
