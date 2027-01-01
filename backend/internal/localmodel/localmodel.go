// Package localmodel runs a small local model (Ollama) on demand: the server is started on the first request,
// stopped when it has been idle, and only ever stopped by the node that started it. Memory settings are fixed here.
package localmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
)

// Fixed limits. The memory-related server settings are not configurable by users, tools or API callers.
const (
	DefaultHost       = "127.0.0.1:11434"
	ContextLength     = 4096
	DefaultMaxTokens  = 512
	MaxMaxTokens      = 2048
	DefaultModel      = "qwen3:4b-instruct"
	DefaultIdleStop   = 180 * time.Second
	defaultStartWait  = 20 * time.Second
	defaultBusyWait   = 60 * time.Second
	defaultChatWait   = 5 * time.Minute
	stopGrace         = 5 * time.Second
	charsPerTokenSafe = 3 // conservative chars-per-token estimate for the prompt length check
)

// fixedEnv is the server's memory configuration (OLLAMA_HOST is added per service).
var fixedEnv = []string{
	"OLLAMA_FLASH_ATTENTION=1",
	"OLLAMA_KV_CACHE_TYPE=q8_0",
	"OLLAMA_CONTEXT_LENGTH=" + strconv.Itoa(ContextLength),
	"OLLAMA_KEEP_ALIVE=2m",
	"OLLAMA_MAX_LOADED_MODELS=1",
}

// fallbackBinary is where Homebrew puts ollama (a variable so tests can point it elsewhere).
var fallbackBinary = "/opt/homebrew/opt/ollama/bin/ollama"

// Config is the local-model account's settings, read on every use so edits apply without a restart.
type Config struct {
	AccountID string
	Command   string        // "": ollama from PATH, then the Homebrew location
	Model     string        // "": DefaultModel
	IdleStop  time.Duration // 0: DefaultIdleStop
}

// Status is what GET /local-model reports.
type Status struct {
	AccountID     *string `json:"account_id"`
	State         string  `json:"state"` // stopped | starting | ready | stopping | error
	Model         string  `json:"model"`
	StartedByUs   bool    `json:"started_by_us"`
	IdleStopInSec int     `json:"idle_stop_in_secs"` // seconds until the idle stop, 0 when no timer runs
	Error         string  `json:"error"`
}

// Options configure a Service.
type Options struct {
	Account   func(ctx context.Context) (Config, bool) // the local-llm account served by this node
	PidFile   string
	OnState   func(Status)
	Host      string           // default DefaultHost (tests use another port)
	StartWait time.Duration    // default 20 s
	BusyWait  time.Duration    // default 60 s
	OnPull    func(PullStatus) // progress of a model download
	Clock     clock.Clock      // the idle-stop timer (nil: the wall clock)
}

// Service is the node's local model server.
type Service struct {
	o    Options
	clk  clock.Clock
	host string

	mu       sync.Mutex
	state    string
	err      string
	leases   int
	cmd      *exec.Cmd
	exited   chan struct{}
	ours     bool
	idle     clock.Timer
	idleAt   time.Time     // on o.Clock
	starting chan struct{} // closed when the start attempt finished
	closed   bool

	busy chan struct{} // size-1 semaphore: one request at a time

	pullMu sync.Mutex
	pull   *pullRun // the running or last model download
	http   *http.Client
}

// New creates the service. It does nothing until a lease is acquired.
func New(o Options) *Service {
	s := &Service{o: o, clk: clock.Or(o.Clock), host: o.Host, state: "stopped", busy: make(chan struct{}, 1), http: &http.Client{}}
	if s.host == "" {
		s.host = DefaultHost
	}
	if s.o.StartWait == 0 {
		s.o.StartWait = defaultStartWait
	}
	if s.o.BusyWait == 0 {
		s.o.BusyWait = defaultBusyWait
	}
	return s
}

func (s *Service) config(ctx context.Context) (Config, bool) {
	if s.o.Account == nil {
		return Config{}, false
	}
	c, ok := s.o.Account(ctx)
	if !ok {
		return c, false
	}
	if c.Model == "" {
		c.Model = DefaultModel
	}
	if c.IdleStop <= 0 {
		c.IdleStop = DefaultIdleStop
	}
	return c, true
}

// Status reports the current state.
func (s *Service) Status(ctx context.Context) Status {
	cfg, ok := s.config(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{State: s.state, StartedByUs: s.ours, Error: s.err, Model: cfg.Model}
	if ok {
		id := cfg.AccountID
		st.AccountID = &id
	}
	if !s.idleAt.IsZero() && s.idle != nil {
		if d := s.idleAt.Sub(s.clk.Now()); d > 0 {
			st.IdleStopInSec = int(d.Seconds() + 0.5)
		}
	}
	return st
}

func (s *Service) publish() {
	if s.o.OnState != nil {
		go func() { s.o.OnState(s.Status(context.Background())) }() // not under s.mu: Status takes it
	}
}

func (s *Service) setState(state, errText string) { // s.mu held
	s.state, s.err = state, errText
	s.publish()
}

// Acquire takes a lease on the running server, starting it if nothing answers on the address. The returned func
// releases the lease; when the last lease is released the idle timer starts.
func (s *Service) Acquire(ctx context.Context) (func(), error) {
	cfg, ok := s.config(ctx)
	if !ok {
		return nil, errors.New("local model not available: no local model account on this node (add a provider \"ollama\" account in Settings)")
	}
	return s.acquireWith(ctx, cfg)
}

func (s *Service) acquireWith(ctx context.Context, cfg Config) (func(), error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("local model not available: the node is shutting down")
	}
	s.leases++
	if s.idle != nil {
		s.idle.Stop()
		s.idle, s.idleAt = nil, time.Time{}
	}
	release := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.leases--
		if s.leases == 0 && s.state == "ready" && s.ours && !s.closed {
			s.startIdleTimer(cfg.IdleStop)
		}
	}
	for {
		switch s.state {
		case "ready":
			ours, exited := s.ours, s.exited
			s.mu.Unlock()
			alive := true
			if ours {
				select {
				case <-exited:
					alive = false
				default:
				}
			} else {
				alive = s.healthy(ctx)
			}
			s.mu.Lock()
			if alive {
				s.mu.Unlock()
				return release, nil
			}
			// the server went away since the last use: start again
			s.cmd, s.ours = nil, false
			s.removePid()
			s.setState("stopped", "")
		case "starting":
			ch := s.starting
			s.mu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
				s.mu.Lock()
				s.leases--
				s.mu.Unlock()
				return nil, ctx.Err()
			}
			s.mu.Lock()
			if s.state != "ready" {
				e := s.err
				s.leases--
				s.mu.Unlock()
				return nil, errors.New(e)
			}
		case "stopping":
			ch := s.exited
			s.mu.Unlock()
			if ch != nil {
				select {
				case <-ch:
				case <-time.After(stopGrace + 2*time.Second):
				}
			}
			s.mu.Lock()
			if s.state == "stopping" {
				s.state = "stopped"
			}
		default: // stopped | error: start (or adopt) the server
			s.state, s.err = "starting", ""
			s.starting = make(chan struct{})
			ch := s.starting
			s.publish()
			s.mu.Unlock()
			err := s.start(ctx, cfg)
			s.mu.Lock()
			if err != nil {
				s.setState("error", err.Error())
				s.leases--
				close(ch)
				s.mu.Unlock()
				return nil, errors.New(err.Error())
			}
			s.setState("ready", "")
			close(ch)
		}
	}
}

func (s *Service) startIdleTimer(d time.Duration) { // s.mu held
	s.idleAt = s.clk.Now().Add(d)
	s.idle = s.clk.AfterFunc(d, func() {
		s.mu.Lock()
		if s.leases > 0 || s.closed {
			s.mu.Unlock()
			return
		}
		s.idle, s.idleAt = nil, time.Time{}
		s.mu.Unlock()
		s.stopOurs()
	})
	s.publish()
}

func (s *Service) url(path string) string { return "http://" + s.host + path }

func (s *Service) healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", s.url("/api/version"), nil)
	resp, err := s.http.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// start adopts a server that already answers (never stopped by us) or launches one and waits for /api/version.
func (s *Service) start(ctx context.Context, cfg Config) error {
	if s.healthy(ctx) {
		s.mu.Lock()
		s.ours = false
		s.mu.Unlock()
		return nil
	}
	bin, err := resolveBinary(cfg.Command)
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "serve")
	cmd.Env = serverEnv(s.host)
	var tail tailBuffer
	cmd.Stdout, cmd.Stderr = &tail, &tail
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("local model not available: cannot start %s: %v", bin, err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	s.writePid(cmd.Process.Pid, bin)
	s.mu.Lock()
	s.cmd, s.exited, s.ours = cmd, exited, true
	s.mu.Unlock()
	deadline := time.Now().Add(s.o.StartWait)
	for time.Now().Before(deadline) {
		if s.healthy(ctx) {
			return nil
		}
		select {
		case <-exited:
			s.dropProcess()
			return fmt.Errorf("local model not available: the server exited at startup: %s", tail.String())
		case <-ctx.Done():
			s.killGroup(cmd, exited)
			s.dropProcess()
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	s.killGroup(cmd, exited)
	s.dropProcess()
	return fmt.Errorf("local model not available: the server did not answer within %d seconds", int(s.o.StartWait.Seconds()))
}

func (s *Service) dropProcess() {
	s.mu.Lock()
	s.cmd, s.ours = nil, false
	s.mu.Unlock()
	s.removePid()
}

// stopOurs stops the server this node started: SIGTERM to the process group, SIGKILL after a grace period.
func (s *Service) stopOurs() {
	s.mu.Lock()
	if !s.ours || s.cmd == nil || s.state == "stopping" || s.state == "stopped" {
		s.mu.Unlock()
		return
	}
	cmd, exited := s.cmd, s.exited
	s.setState("stopping", "")
	s.mu.Unlock()
	s.killGroup(cmd, exited)
	s.removePid()
	s.mu.Lock()
	s.cmd, s.ours = nil, false
	s.setState("stopped", "")
	s.mu.Unlock()
}

func (s *Service) killGroup(cmd *exec.Cmd, exited chan struct{}) {
	pid := cmd.Process.Pid
	syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(stopGrace):
		syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
		}
	}
}

// Start makes sure the server is up (a lease that is released at once, so the idle timer starts).
func (s *Service) Start(ctx context.Context) error {
	release, err := s.Acquire(ctx)
	if err != nil {
		return err
	}
	release()
	return nil
}

// Stop stops the server if this node started it and nothing is using it.
func (s *Service) Stop(ctx context.Context) error {
	s.mu.Lock()
	switch {
	case s.leases > 0:
		s.mu.Unlock()
		return errors.New("the local model is in use")
	case s.state == "ready" && !s.ours:
		s.mu.Unlock()
		return errors.New("the server was not started by Meowstro; not stopping it")
	}
	if s.idle != nil {
		s.idle.Stop()
		s.idle, s.idleAt = nil, time.Time{}
	}
	s.mu.Unlock()
	s.stopOurs()
	return nil
}

// Shutdown stops the server we started (node shutdown) and refuses further leases.
func (s *Service) Shutdown() {
	s.mu.Lock()
	s.closed = true
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	s.mu.Unlock()
	s.stopOurs()
}

// AccountRemoved stops the server we started when the account is deleted.
func (s *Service) AccountRemoved() {
	s.mu.Lock()
	if s.idle != nil {
		s.idle.Stop()
		s.idle, s.idleAt = nil, time.Time{}
	}
	s.mu.Unlock()
	s.stopOurs()
}

// CleanupStale kills a server left behind by a previous run of the node (a pid file naming an ollama process).
func (s *Service) CleanupStale() {
	if s.o.PidFile == "" {
		return
	}
	b, err := os.ReadFile(s.o.PidFile)
	if err != nil {
		return
	}
	defer os.Remove(s.o.PidFile)
	var p struct {
		Pid     int    `json:"pid"`
		Command string `json:"command"`
	}
	if json.Unmarshal(b, &p) != nil || p.Pid <= 1 {
		return
	}
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(p.Pid)).Output()
	if err != nil || !strings.Contains(string(out), filepath.Base(p.Command)) {
		return // gone, or the pid now belongs to something else
	}
	syscall.Kill(-p.Pid, syscall.SIGTERM)
	time.Sleep(200 * time.Millisecond)
	for i := 0; i < 20; i++ {
		if syscall.Kill(p.Pid, 0) != nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	syscall.Kill(-p.Pid, syscall.SIGKILL)
}

func (s *Service) writePid(pid int, command string) {
	if s.o.PidFile == "" {
		return
	}
	b, _ := json.Marshal(map[string]any{"pid": pid, "command": command})
	os.WriteFile(s.o.PidFile, b, 0o600)
}

func (s *Service) removePid() {
	if s.o.PidFile != "" {
		os.Remove(s.o.PidFile)
	}
}

func resolveBinary(command string) (string, error) {
	if command != "" {
		if p, err := exec.LookPath(command); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("local model not available: the ollama binary %q was not found; install Ollama or fix the account's command", command)
	}
	if p, err := exec.LookPath("ollama"); err == nil {
		return p, nil
	}
	if _, err := os.Stat(fallbackBinary); err == nil {
		return fallbackBinary, nil
	}
	return "", errors.New("local model not available: the ollama binary was not found (install Ollama, e.g. `brew install ollama`, or set the account's command)")
}

// serverEnv is the environment of the server process: the node's environment without any OLLAMA_* variable, plus the fixed block.
func serverEnv(host string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "OLLAMA_") {
			env = append(env, kv)
		}
	}
	env = append(env, fixedEnv...)
	return append(env, "OLLAMA_HOST="+host)
}

// tailBuffer keeps the last bytes written to it (the server's startup error).
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 1024 {
		t.b = t.b[len(t.b)-1024:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// ---------- chat ----------

// ChatRequest is one call to the model.
type ChatRequest struct {
	Prompt    string
	System    string
	MaxTokens int
}

// ChatResult is the model's answer.
type ChatResult struct {
	Text  string `json:"text"`
	Model string `json:"model"`
	MS    int64  `json:"ms"`
}

// Chat asks the local model. One request at a time per node; it never uses any other model.
func (s *Service) Chat(ctx context.Context, req ChatRequest) (ChatResult, error) {
	cfg, ok := s.config(ctx)
	if !ok {
		return ChatResult{}, errors.New("local model not available: no local model account on this node (add a provider \"ollama\" account in Settings)")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return ChatResult{}, errors.New("prompt is required")
	}
	max := req.MaxTokens
	if max <= 0 {
		max = DefaultMaxTokens
	}
	if max > MaxMaxTokens {
		max = MaxMaxTokens
	}
	if est := (len(req.Prompt)+len(req.System))/charsPerTokenSafe + max; est > ContextLength {
		return ChatResult{}, fmt.Errorf("prompt too long for the %d context (about %d tokens of prompt plus up to %d to answer)", ContextLength, (len(req.Prompt)+len(req.System))/charsPerTokenSafe, max)
	}
	select {
	case s.busy <- struct{}{}:
	case <-time.After(s.o.BusyWait):
		return ChatResult{}, errors.New("local model busy: another request has been running for over a minute, try again later")
	case <-ctx.Done():
		return ChatResult{}, ctx.Err()
	}
	defer func() { <-s.busy }()
	release, err := s.Acquire(ctx)
	if err != nil {
		return ChatResult{}, err
	}
	defer release()

	var msgs []map[string]string
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": req.Prompt})
	body, _ := json.Marshal(map[string]any{"model": cfg.Model, "messages": msgs, "stream": false, "think": false, "options": map[string]any{"num_predict": max}})
	ctx, cancel := context.WithTimeout(ctx, defaultChatWait)
	defer cancel()
	hreq, _ := http.NewRequestWithContext(ctx, "POST", s.url("/api/chat"), bytes.NewReader(body))
	hreq.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := s.http.Do(hreq)
	if err != nil {
		return ChatResult{}, fmt.Errorf("local model not available: the server did not answer (%v)", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.Unmarshal(raw, &e)
		if resp.StatusCode == 404 || strings.Contains(e.Error, "not found") {
			return ChatResult{}, fmt.Errorf("local model not available: model %s is not installed, run `ollama pull %s`", cfg.Model, cfg.Model)
		}
		return ChatResult{}, fmt.Errorf("local model error: %s", firstNonEmpty(e.Error, resp.Status))
	}
	var out struct {
		Message         struct{ Content string } `json:"message"` // message.thinking is never read: it must not leak into the answer
		PromptEvalCount int                      `json:"prompt_eval_count"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return ChatResult{}, fmt.Errorf("local model error: unreadable answer (%v)", err)
	}
	if out.PromptEvalCount >= ContextLength-16 {
		return ChatResult{}, fmt.Errorf("prompt too long for the %d context (the server would have truncated it)", ContextLength)
	}
	text := out.Message.Content
	// some models reason out loud in the content and close it with </think>: only what follows the last one is the answer
	if i := strings.LastIndex(text, "</think>"); i >= 0 {
		text = text[i+len("</think>"):]
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return ChatResult{}, fmt.Errorf("model produced no answer within max_tokens: it seems to be a reasoning model; use a non-reasoning model such as %s or raise max_tokens", DefaultModel)
	}
	return ChatResult{Text: text, Model: cfg.Model, MS: time.Since(start).Milliseconds()}, nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
