package api_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

type fakeApp struct{ calls chan string }

func (f fakeApp) QuitUI() { f.calls <- "quit" }

func (f fakeApp) Relaunch() { f.calls <- "relaunch" }

func (e *env) fakeShutdown() (fakeApp, chan int) {
	app, exit := fakeApp{make(chan string, 4)}, make(chan int, 1)
	e.m.Cfg.App = app
	e.m.Cfg.Exit = func(c int) { exit <- c }
	return app, exit
}

func TestAdminShutdown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	app, exit := e.fakeShutdown()
	var out map[string]any
	if c := e.do("POST", "/admin/shutdown", map[string]any{"restart": true}, &out); c != 202 || out["restart"] != true {
		t.Fatalf("shutdown: %d %v", c, out)
	}
	select {
	case c := <-exit:
		if c != 0 {
			t.Fatalf("exit code %d", c)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("node did not exit")
	}
	if a, b := <-app.calls, <-app.calls; a != "quit" || b != "relaunch" {
		t.Fatalf("order %s %s", a, b)
	}
}

func TestAdminShutdownPlainAndPairing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key, _ := auth.LoadSecretFile(filepath.Join(dir, "pairing-key"))
	e := newEnvAuth(t, auth.Config{PairingKey: key, PairingFile: filepath.Join(dir, "pairing-key")})
	app, exit := e.fakeShutdown()
	// a paired peer may not shut this node down
	tok := e.tok
	e.tok = key
	if c := e.do("POST", "/admin/shutdown", nil, nil); c != 403 {
		t.Fatalf("pairing key: want 403, got %d", c)
	}
	e.tok = tok
	if c := e.do("POST", "/admin/shutdown", nil, nil); c != 202 {
		t.Fatalf("want 202, got %d", c)
	}
	<-exit
	if a := <-app.calls; a != "quit" {
		t.Fatal(a)
	}
	select {
	case a := <-app.calls:
		t.Fatalf("no restart requested, got %s", a)
	default:
	}
}

func TestShutdownAppTool(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	app, exit := e.fakeShutdown()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var busy store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Busy", "account_id": acc.ID, "task": "sleep 20000"}, &busy)
	eventually(t, "busy working", func() bool {
		var x store.Agent
		e.must("GET", "/agents/"+busy.ID, nil, &x)
		return x.Status == "working"
	})
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool shutdown_app {\"restart\":true}"}, &pv)
	eventually(t, "refused", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "refused") && strings.Contains(tr, "Busy")
	})
	select {
	case <-exit:
		t.Fatal("must not shut down while a cat is working")
	case <-time.After(1500 * time.Millisecond):
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool shutdown_app {"restart":true,"force":true}`}, nil)
	select {
	case <-exit:
	case <-time.After(15 * time.Second):
		t.Fatal("forced shutdown did not happen")
	}
	if a, b := <-app.calls, <-app.calls; a != "quit" || b != "relaunch" {
		t.Fatalf("order %s %s", a, b)
	}
}
