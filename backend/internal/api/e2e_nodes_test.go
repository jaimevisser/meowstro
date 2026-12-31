package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAuthRequired(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp, _ := http.Get(e.url + "/api/v1/info")
	if resp.StatusCode != 401 {
		t.Fatalf("want 401 got %d", resp.StatusCode)
	}
	var info map[string]any
	e.must("GET", "/info", nil, &info)
	if info["version"] != "test" {
		t.Fatal(info)
	}
}

func TestStorageInfo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var st struct {
		DataDir      string `json:"data_dir"`
		Configurable bool   `json:"configurable"`
	}
	e.must("GET", "/storage", nil, &st)
	if st.DataDir == "" || st.Configurable {
		t.Fatalf("storage %+v", st) // test nodes use an explicit data dir, so it is not configurable
	}
	if code := e.do("POST", "/storage", map[string]any{"path": "/tmp/x"}, nil); code != 400 {
		t.Fatalf("move on a fixed data dir: %d", code)
	}
}

func TestRenameNode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var info struct{ Node store.Node }
	e.must("GET", "/info", nil, &info)
	if code := e.do("PATCH", "/nodes/"+info.Node.ID, map[string]any{"name": " "}, nil); code != 400 {
		t.Fatalf("blank name should be 400, got %d", code)
	}
	var n store.Node
	e.must("PATCH", "/nodes/"+info.Node.ID, map[string]any{"name": "Oak"}, &n)
	if n.Name != "Oak" {
		t.Fatalf("name = %q", n.Name)
	}
	e.must("GET", "/info", nil, &info)
	if info.Node.Name != "Oak" {
		t.Fatalf("info name = %q", info.Node.Name)
	}
	if code := e.do("PATCH", "/nodes/nope", map[string]any{"name": "x"}, nil); code != 404 {
		t.Fatalf("unknown node should be 404, got %d", code)
	}
}

// Nodes pair with a key: a headless node's pairing key is all a peer needs, and the key can be rotated.
func TestPairingKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key, err := auth.LoadSecretFile(filepath.Join(dir, "pairing-key"))
	if err != nil {
		t.Fatal(err)
	}
	lab := newEnvAuth(t, auth.Config{PairingKey: key, PairingFile: filepath.Join(dir, "pairing-key")})
	mac := newEnv(t)

	// wrong key is refused with a helpful message and nothing is stored
	var errBody map[string]any
	if code := mac.do("POST", "/nodes", map[string]string{"url": lab.url, "key": "not-the-key-not-the-key-not-the-key"}, &errBody); code != 400 {
		t.Fatalf("wrong key: want 400, got %d", code)
	}
	if !strings.Contains(fmt.Sprint(errBody), "pairing key") {
		t.Fatalf("message should mention the pairing key: %v", errBody)
	}
	// the right key pairs
	var n store.Node
	if code := mac.do("POST", "/nodes", map[string]string{"url": lab.url, "key": key}, &n); code != 200 || n.ID != lab.m.NodeID {
		t.Fatalf("pair: %d %+v", code, n)
	}
	// non-http urls are refused
	if code := mac.do("POST", "/nodes", map[string]string{"url": "file:///etc/passwd", "key": key}, nil); code != 400 {
		t.Fatalf("file url: want 400, got %d", code)
	}

	// a peer using the pairing key can use the API but can neither read nor rotate the key
	peer := *lab
	peer.tok = key
	if code := peer.do("GET", "/info", nil, nil); code != 200 {
		t.Fatalf("peer /info: %d", code)
	}
	if code := peer.do("GET", "/pairing", nil, nil); code != 403 {
		t.Fatalf("peer GET /pairing: want 403, got %d", code)
	}
	if code := peer.do("POST", "/pairing/rotate", nil, nil); code != 403 {
		t.Fatalf("peer rotate: want 403, got %d", code)
	}

	// the node's owner (local token) can read and rotate it; the old key then stops working
	var pk struct {
		Enabled bool
		Key     string
	}
	if code := lab.do("GET", "/pairing", nil, &pk); code != 200 || !pk.Enabled || pk.Key != key {
		t.Fatalf("GET /pairing: %d %+v", code, pk)
	}
	if code := lab.do("POST", "/pairing/rotate", nil, &pk); code != 200 || pk.Key == key || len(pk.Key) < 32 {
		t.Fatalf("rotate: %d %+v", code, pk)
	}
	if code := peer.do("GET", "/info", nil, nil); code != 401 {
		t.Fatalf("old key after rotate: want 401, got %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pairing-key")); strings.TrimSpace(string(b)) != pk.Key {
		t.Fatal("rotated key was not persisted")
	}
	peer.tok = pk.Key
	if code := peer.do("GET", "/info", nil, nil); code != 200 {
		t.Fatalf("new key: %d", code)
	}
}

// With pairing disabled there is nothing to rotate and the endpoint says so.
func TestPairingDisabled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var pk struct{ Enabled bool }
	if code := e.do("GET", "/pairing", nil, &pk); code != 200 || pk.Enabled {
		t.Fatalf("want disabled, got %d %+v", code, pk)
	}
	if code := e.do("POST", "/pairing/rotate", nil, nil); code != 400 {
		t.Fatalf("rotate while disabled: want 400, got %d", code)
	}
}

func TestAttributionEmail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var a struct{ Email, Default string }
	e.must("GET", "/attribution", nil, &a)
	if a.Email != "cats@meowstro.app" || a.Default != a.Email {
		t.Fatalf("default: %+v", a)
	}
	e.must("PUT", "/attribution", map[string]string{"email": "1+meowstro[bot]@users.noreply.github.com"}, &a)
	if a.Email != "1+meowstro[bot]@users.noreply.github.com" {
		t.Fatalf("set: %+v", a)
	}
	e.must("PUT", "/attribution", map[string]string{"email": ""}, &a)
	if a.Email != a.Default {
		t.Fatalf("reset: %+v", a)
	}
}
