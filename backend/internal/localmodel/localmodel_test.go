package localmodel

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/localmodel/fakeollama"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeollama.EnvVar) == "1" {
		fakeollama.Main()
		return
	}
	os.Exit(m.Run())
}

func freeHost(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// fakeBinary is a script named ollama that runs this test binary as the fake server.
func fakeBinary(t *testing.T) string {
	exe, _ := os.Executable()
	p := filepath.Join(t.TempDir(), "ollama")
	os.WriteFile(p, []byte("#!/bin/sh\n"+fakeollama.EnvVar+"=1 exec '"+exe+"' \"$@\"\n"), 0o755)
	return p
}

func newSvc(t *testing.T, cfg Config) (*Service, string) {
	host := freeHost(t)
	pid := filepath.Join(t.TempDir(), "local-model.pid")
	s := New(Options{Host: host, PidFile: pid, StartWait: 10 * time.Second, BusyWait: 300 * time.Millisecond,
		Account: func(context.Context) (Config, bool) { return cfg, true }})
	t.Cleanup(s.Shutdown)
	return s, host
}

func up(host string) bool {
	c := http.Client{Timeout: 300 * time.Millisecond}
	r, err := c.Get("http://" + host + "/api/version")
	if err != nil {
		return false
	}
	r.Body.Close()
	return true
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestLazyStartChatAndIdleStop(t *testing.T) {
	s, host := newSvc(t, Config{AccountID: "acc1", Command: fakeBinary(t), Model: "qwen3:4b", IdleStop: 400 * time.Millisecond})
	ctx := context.Background()
	if up(host) || s.Status(ctx).State != "stopped" {
		t.Fatal("nothing may start before the first request")
	}
	res, err := s.Chat(ctx, ChatRequest{Prompt: "hello there", System: "be brief"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "fake reply to: hello there") || !strings.Contains(res.Text, "num_predict 512") || res.Model != "qwen3:4b" {
		t.Fatalf("result %+v", res)
	}
	st := s.Status(ctx)
	if st.State != "ready" || !st.StartedByUs || st.AccountID == nil || *st.AccountID != "acc1" {
		t.Fatalf("status %+v", st)
	}
	// the fixed memory block, regardless of the node's own environment
	t.Setenv("OLLAMA_CONTEXT_LENGTH", "999999")
	r, _ := http.Get("http://" + host + "/_env")
	var env map[string]string
	json.NewDecoder(r.Body).Decode(&env)
	r.Body.Close()
	want := map[string]string{"OLLAMA_FLASH_ATTENTION": "1", "OLLAMA_KV_CACHE_TYPE": "q8_0", "OLLAMA_CONTEXT_LENGTH": "4096", "OLLAMA_KEEP_ALIVE": "2m", "OLLAMA_MAX_LOADED_MODELS": "1", "OLLAMA_HOST": host}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("%s=%q, want %q (env %v)", k, env[k], v, env)
		}
	}
	if _, err := os.Stat(s.o.PidFile); err != nil {
		t.Fatal("pid file missing")
	}
	// idle stop
	waitFor(t, "idle stop", func() bool { return s.Status(ctx).State == "stopped" })
	waitFor(t, "process gone", func() bool { return !up(host) })
	if _, err := os.Stat(s.o.PidFile); !os.IsNotExist(err) {
		t.Fatal("pid file left behind")
	}
	// and it starts again on demand
	if _, err := s.Chat(ctx, ChatRequest{Prompt: "again"}); err != nil {
		t.Fatal(err)
	}
}

func TestLeasesKeepServerUp(t *testing.T) {
	s, host := newSvc(t, Config{Command: fakeBinary(t), IdleStop: 200 * time.Millisecond})
	ctx := context.Background()
	r1, err := s.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r1()
	time.Sleep(500 * time.Millisecond)
	if !up(host) || s.Status(ctx).State != "ready" {
		t.Fatal("stopped while a lease was held")
	}
	if err := s.Stop(ctx); err == nil {
		t.Fatal("Stop must refuse while in use")
	}
	r2()
	if st := s.Status(ctx); st.IdleStopInSec < 0 {
		t.Fatalf("status %+v", st)
	}
	waitFor(t, "stop after the last release", func() bool { return !up(host) })
}

func TestNeverStopsAForeignServer(t *testing.T) {
	host := freeHost(t)
	bin := fakeBinary(t)
	// a server the user started by hand
	cmd := exec.Command(bin, "serve")
	cmd.Env = append(os.Environ(), "OLLAMA_HOST="+host)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() }()
	waitFor(t, "foreign server", func() bool { return up(host) })
	s := New(Options{Host: host, Account: func(context.Context) (Config, bool) {
		return Config{Command: bin, IdleStop: 100 * time.Millisecond}, true
	}})
	defer s.Shutdown()
	ctx := context.Background()
	if _, err := s.Chat(ctx, ChatRequest{Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(ctx); st.State != "ready" || st.StartedByUs {
		t.Fatalf("status %+v", st)
	}
	time.Sleep(500 * time.Millisecond)
	if !up(host) {
		t.Fatal("stopped a server we did not start")
	}
	if err := s.Stop(ctx); err == nil {
		t.Fatal("Stop must refuse a foreign server")
	}
	s.Shutdown()
	if !up(host) {
		t.Fatal("shutdown stopped a server we did not start")
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	// no account
	none := New(Options{Account: func(context.Context) (Config, bool) { return Config{}, false }})
	if _, err := none.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "no local model account") {
		t.Fatalf("no account: %v", err)
	}
	// missing binary
	s, _ := newSvc(t, Config{Command: "/nonexistent/ollama-binary"})
	if _, err := s.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "binary") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing binary: %v", err)
	}
	if st := s.Status(ctx); st.State != "error" || st.Error == "" {
		t.Fatalf("status after failure %+v", st)
	}
	// a server that never comes up
	script := filepath.Join(t.TempDir(), "ollama")
	os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
	host := freeHost(t)
	slow := New(Options{Host: host, StartWait: 600 * time.Millisecond, Account: func(context.Context) (Config, bool) { return Config{Command: script}, true }})
	defer slow.Shutdown()
	if _, err := slow.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("never up: %v", err)
	}
	// a server that dies at startup
	os.WriteFile(script, []byte("#!/bin/sh\necho boom >&2\nexit 3\n"), 0o755)
	dead := New(Options{Host: freeHost(t), StartWait: 5 * time.Second, Account: func(context.Context) (Config, bool) { return Config{Command: script}, true }})
	defer dead.Shutdown()
	if _, err := dead.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "exited at startup") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("dies at startup: %v", err)
	}

	// model not installed, caps, long prompt, busy
	m, _ := newSvc(t, Config{Command: fakeBinary(t), Model: "missing:model", IdleStop: time.Minute})
	if _, err := m.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "ollama pull missing:model") {
		t.Fatalf("missing model: %v", err)
	}
	c, _ := newSvc(t, Config{Command: fakeBinary(t), Model: "qwen3:4b", IdleStop: time.Minute})
	if r, err := c.Chat(ctx, ChatRequest{Prompt: "x", MaxTokens: 100000}); err != nil || !strings.Contains(r.Text, "num_predict 2048") {
		t.Fatalf("max tokens cap: %v %+v", err, r)
	}
	if r, err := c.Chat(ctx, ChatRequest{Prompt: "x", MaxTokens: 64}); err != nil || !strings.Contains(r.Text, "num_predict 64") {
		t.Fatalf("max tokens: %v %+v", err, r)
	}
	if _, err := c.Chat(ctx, ChatRequest{Prompt: strings.Repeat("word ", 4000)}); err == nil || !strings.Contains(err.Error(), "prompt too long for the 4096 context") {
		t.Fatalf("long prompt: %v", err)
	}
	c.busy <- struct{}{} // a request is in flight
	if _, err := c.Chat(ctx, ChatRequest{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("busy: %v", err)
	}
	<-c.busy
}

func TestShutdownAndStalePid(t *testing.T) {
	s, host := newSvc(t, Config{Command: fakeBinary(t), IdleStop: time.Minute})
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !up(host) {
		t.Fatal("not up")
	}
	s.Shutdown()
	waitFor(t, "stopped on shutdown", func() bool { return !up(host) })
	if _, err := s.Acquire(ctx); err == nil {
		t.Fatal("lease after shutdown")
	}

	// a server left behind by a node that was killed: the pid file names it, startup kills it
	dir := t.TempDir()
	script := filepath.Join(dir, "ollama")
	os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755)
	cmd := exec.Command(script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	pid := filepath.Join(dir, "local-model.pid")
	b, _ := json.Marshal(map[string]any{"pid": cmd.Process.Pid, "command": script})
	os.WriteFile(pid, b, 0o600)
	New(Options{PidFile: pid}).CleanupStale()
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Fatal("stale server still running")
	}
	if _, err := os.Stat(pid); !os.IsNotExist(err) {
		t.Fatal("pid file not removed")
	}

	// a pid file whose pid belongs to something else is left alone
	other := exec.Command("sleep", "30")
	other.Start()
	defer func() { other.Process.Kill(); other.Wait() }()
	b, _ = json.Marshal(map[string]any{"pid": other.Process.Pid, "command": "/opt/ollama"})
	os.WriteFile(pid, b, 0o600)
	New(Options{PidFile: pid}).CleanupStale()
	if err := syscall.Kill(other.Process.Pid, 0); err != nil {
		t.Fatalf("killed an unrelated process: %v", err)
	}
	_ = fmt.Sprint
}

func newSetupSvc(t *testing.T, cfg *Config, pulls *[]PullStatus, mu *sync.Mutex) (*Service, string) {
	host := freeHost(t)
	s := New(Options{Host: host, PidFile: filepath.Join(t.TempDir(), "local-model.pid"), StartWait: 10 * time.Second,
		Account: func(context.Context) (Config, bool) {
			if cfg == nil {
				return Config{}, false
			}
			return *cfg, true
		},
		OnPull: func(p PullStatus) { mu.Lock(); *pulls = append(*pulls, p); mu.Unlock() }})
	t.Cleanup(s.Shutdown)
	return s, host
}

func TestSetupDetectsBinary(t *testing.T) {
	var mu sync.Mutex
	var pulls []PullStatus
	// nothing on PATH and no Homebrew install: not found, with the hint, and nothing is started
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	old := fallbackBinary
	fallbackBinary = filepath.Join(empty, "nope")
	defer func() { fallbackBinary = old }()
	s, host := newSetupSvc(t, nil, &pulls, &mu)
	info := s.Setup(context.Background())
	if info.Binary.Found || info.Binary.InstallHint != "brew install ollama" || info.Binary.Path != "" || len(info.Models) != 0 || info.State != "stopped" || up(host) {
		t.Fatalf("missing binary: %+v", info)
	}
	if len(info.Suggested) == 0 || info.Suggested[0].Name != "qwen3:4b-instruct" || info.Suggested[0].Installed {
		t.Fatalf("suggested: %+v", info.Suggested)
	}
	if _, err := s.StartPull(context.Background(), "qwen3:4b"); err == nil || !strings.Contains(err.Error(), "binary was not found") {
		t.Fatalf("pull without binary: %v", err)
	}
	// the Homebrew location is found when PATH has nothing
	fallbackBinary = fakeBinary(t)
	info = s.Setup(context.Background())
	if !info.Binary.Found || info.Binary.Path != fallbackBinary {
		t.Fatalf("homebrew fallback: %+v", info.Binary)
	}
	// found: installed models are read through a lease and the idle timer stops the server again
	if len(info.Models) != 1 || info.Models[0].Name != "qwen3:4b-instruct" || !info.Models[0].Installed || info.Models[0].SizeBytes == 0 {
		t.Fatalf("models: %+v", info.Models)
	}
	if !info.Suggested[0].Installed {
		t.Fatalf("suggested should show qwen3:4b installed: %+v", info.Suggested)
	}
	if !up(host) {
		t.Fatal("the lease should have started the server")
	}
}

func TestPullProgressCancelAndErrors(t *testing.T) {
	var mu sync.Mutex
	var pulls []PullStatus
	cfg := &Config{AccountID: "a", Command: fakeBinary(t), Model: "qwen3:4b", IdleStop: 300 * time.Millisecond}
	s, host := newSetupSvc(t, cfg, &pulls, &mu)
	ctx := context.Background()
	st, err := s.StartPull(ctx, "tiny:model")
	if err != nil || st.State != "pulling" {
		t.Fatalf("start pull: %+v %v", st, err)
	}
	if _, err := s.StartPull(ctx, "other:model"); err != ErrPullBusy {
		t.Fatalf("second pull: %v", err)
	}
	waitFor(t, "pull done", func() bool { p := s.PullStatus(); return p != nil && p.State == "done" })
	mu.Lock()
	first, last := pulls[0], pulls[len(pulls)-1]
	mu.Unlock()
	if first.State != "pulling" || last.State != "done" || last.Model != "tiny:model" || last.Total != 1000 || last.Completed != 1000 {
		t.Fatalf("progress events: first %+v last %+v", first, last)
	}
	info := s.Setup(ctx)
	found := false
	for _, m := range info.Models {
		found = found || m.Name == "tiny:model"
	}
	if !found || info.Pull == nil || info.Pull.State != "done" {
		t.Fatalf("pulled model not listed: %+v", info)
	}
	waitFor(t, "idle stop after pull", func() bool { return !up(host) })

	// cancel
	if _, err := s.CancelPull(); err != ErrNoPull {
		t.Fatalf("cancel with nothing running: %v", err)
	}
	if _, err := s.StartPull(ctx, "slow:model"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "progress", func() bool { p := s.PullStatus(); return p.Completed > 0 })
	cs, err := s.CancelPull()
	if err != nil || cs.State != "error" || cs.Error != "cancelled" {
		t.Fatalf("cancel: %+v %v", cs, err)
	}
	// the lease is released with the pull, so the server idles out
	waitFor(t, "idle stop after cancel", func() bool { return !up(host) })

	// an error from the server ends the pull with its message
	if _, err := s.StartPull(ctx, "fail:model"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pull error", func() bool { return s.PullStatus().State == "error" })
	if p := s.PullStatus(); !strings.Contains(p.Error, "file does not exist") {
		t.Fatalf("error pull: %+v", p)
	}
	if _, err := s.StartPull(ctx, " "); err == nil {
		t.Fatal("empty model must be refused")
	}
}

func TestChatAnswerCleanup(t *testing.T) {
	ctx := context.Background()
	chat := func(model string) (ChatResult, error) {
		s, _ := newSvc(t, Config{Command: fakeBinary(t), Model: model, IdleStop: time.Minute})
		return s.Chat(ctx, ChatRequest{Prompt: "say hi"})
	}
	// reasoning in the content, closed by </think>: only the text after it is the answer
	if r, err := chat("tags:model"); err != nil || r.Text != "the final answer" {
		t.Fatalf("</think> stripping: %+v %v", r, err)
	}
	// message.thinking is never returned; empty content is a clear error
	if r, err := chat("reasoning:model"); err == nil || !strings.Contains(err.Error(), "no answer within max_tokens") || !strings.Contains(err.Error(), "qwen3:4b-instruct") || strings.Contains(r.Text, "hmm") {
		t.Fatalf("thinking-only: %+v %v", r, err)
	}
	// nothing after a stray </think> is the same error, not the reasoning
	if r, err := chat("stray:model"); err == nil || r.Text != "" {
		t.Fatalf("stray </think>: %+v %v", r, err)
	}
	// a normal answer is untouched
	if r, err := chat("qwen3:4b-instruct"); err != nil || !strings.HasPrefix(r.Text, "fake reply to: say hi") {
		t.Fatalf("normal: %+v %v", r, err)
	}
}
