package localmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// InstallHint is what the UI shows when the binary is missing; Meowstro never runs brew itself.
const InstallHint = "brew install ollama"

// ErrPullBusy is returned when a model download is already running.
var ErrPullBusy = errors.New("a model download is already running")

// ErrNoPull is returned by CancelPull when no download runs.
var ErrNoPull = errors.New("no model download is running")

// BinaryInfo is the detection result for the ollama binary.
type BinaryInfo struct {
	Found       bool   `json:"found"`
	Path        string `json:"path"`
	InstallHint string `json:"install_hint"`
}

// ModelInfo is an installed model.
type ModelInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	Installed bool   `json:"installed"`
}

// Suggestion is a model worth offering in the picker.
type Suggestion struct {
	Name      string  `json:"name"`
	SizeGB    float64 `json:"size_gb"`
	Note      string  `json:"note"`
	Installed bool    `json:"installed"`
}

// SetupInfo is what GET /local-model/setup reports.
type SetupInfo struct {
	Binary    BinaryInfo   `json:"binary"`
	Models    []ModelInfo  `json:"models"`
	Suggested []Suggestion `json:"suggested"`
	State     string       `json:"state"`
	Pull      *PullStatus  `json:"pull"`
}

// PullStatus is a model download's progress (also the local_model.pull event payload).
type PullStatus struct {
	Model     string `json:"model"`
	State     string `json:"state"` // pulling | done | error
	Completed int64  `json:"completed"`
	Total     int64  `json:"total"`
	Error     string `json:"error,omitempty"`
}

type pullRun struct {
	status PullStatus
	cancel context.CancelFunc
}

var suggested = []Suggestion{
	{Name: "qwen3:4b-instruct", SizeGB: 2.5, Note: "no reasoning, fits in 4 GB"},
	{Name: "llama3.2:3b", SizeGB: 2.0, Note: "small and quick"},
	{Name: "gemma3:4b", SizeGB: 3.3, Note: "good at summaries"},
	{Name: "qwen3:4b", SizeGB: 2.5, Note: "reasoning, slow"},
}

// setupConfig is the account's config, or the defaults when no account exists yet (adding one needs setup first).
func (s *Service) setupConfig(ctx context.Context) Config {
	if c, ok := s.config(ctx); ok {
		return c
	}
	return Config{Model: DefaultModel, IdleStop: DefaultIdleStop}
}

// Setup detects the binary and lists the installed models (starting the server briefly through a lease).
func (s *Service) Setup(ctx context.Context) SetupInfo {
	cfg := s.setupConfig(ctx)
	info := SetupInfo{Models: []ModelInfo{}, Suggested: []Suggestion{}, State: s.Status(ctx).State, Pull: s.PullStatus(),
		Binary: BinaryInfo{InstallHint: InstallHint}}
	// a server that is already answering needs no binary (and one we cannot find is not installed)
	bin, err := resolveBinary(cfg.Command)
	if err == nil {
		info.Binary.Found, info.Binary.Path = true, bin
	}
	have := map[string]bool{}
	if info.Binary.Found || s.healthy(ctx) {
		if models, err := s.installed(ctx, cfg); err == nil {
			info.Models = models
			for _, m := range models {
				have[m.Name] = true
			}
		}
	}
	for _, sg := range suggested {
		sg.Installed = have[sg.Name]
		info.Suggested = append(info.Suggested, sg)
	}
	info.State = s.Status(ctx).State
	return info
}

func (s *Service) installed(ctx context.Context, cfg Config) ([]ModelInfo, error) {
	release, err := s.acquireWith(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", s.url("/api/tags"), nil)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Models []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	models := []ModelInfo{}
	for _, m := range out.Models {
		models = append(models, ModelInfo{Name: m.Name, SizeBytes: m.Size, Installed: true})
	}
	return models, nil
}

// PullStatus returns the running or last download, nil when none ran.
func (s *Service) PullStatus() *PullStatus {
	s.pullMu.Lock()
	defer s.pullMu.Unlock()
	if s.pull == nil {
		return nil
	}
	st := s.pull.status
	return &st
}

func (s *Service) setPull(r *pullRun, st PullStatus) {
	s.pullMu.Lock()
	r.status = st
	s.pullMu.Unlock()
	if s.o.OnPull != nil {
		s.o.OnPull(st)
	}
}

// StartPull downloads a model through the server (started with a lease held for the whole download). It returns once
// the download runs; progress goes to Options.OnPull. One download at a time.
func (s *Service) StartPull(ctx context.Context, model string) (PullStatus, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return PullStatus{}, errors.New("model is required")
	}
	cfg := s.setupConfig(ctx)
	if _, err := resolveBinary(cfg.Command); err != nil && !s.healthy(ctx) {
		return PullStatus{}, err
	}
	pctx, cancel := context.WithCancel(context.Background())
	run := &pullRun{cancel: cancel, status: PullStatus{Model: model, State: "pulling"}}
	s.pullMu.Lock()
	if s.pull != nil && s.pull.status.State == "pulling" {
		s.pullMu.Unlock()
		cancel()
		return PullStatus{}, ErrPullBusy
	}
	s.pull = run
	s.pullMu.Unlock()
	release, err := s.acquireWith(ctx, cfg)
	if err != nil {
		cancel()
		s.pullMu.Lock()
		s.pull = nil
		s.pullMu.Unlock()
		return PullStatus{}, err
	}
	s.setPull(run, run.status)
	go func() {
		defer release()
		defer cancel()
		s.runPull(pctx, run, model)
	}()
	return run.status, nil
}

func (s *Service) runPull(ctx context.Context, run *pullRun, model string) {
	st := PullStatus{Model: model, State: "pulling"}
	fail := func(msg string) {
		st.State, st.Error = "error", msg
		s.setPull(run, st)
	}
	body, _ := json.Marshal(map[string]any{"model": model, "stream": true})
	req, _ := http.NewRequestWithContext(ctx, "POST", s.url("/api/pull"), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{}).Do(req) // no timeout: downloads take minutes
	if err != nil {
		if ctx.Err() != nil {
			fail("cancelled")
		} else {
			fail(fmt.Sprintf("the server did not answer (%v)", err))
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		var e struct{ Error string }
		json.Unmarshal(raw, &e)
		fail(firstNonEmpty(e.Error, resp.Status))
		return
	}
	var last time.Time
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l struct {
			Status    string `json:"status"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if l.Error != "" {
			fail(l.Error)
			return
		}
		if l.Status == "success" {
			st.State = "done"
			if st.Total > 0 {
				st.Completed = st.Total
			}
			s.setPull(run, st)
			return
		}
		st.Completed, st.Total = l.Completed, l.Total
		if time.Since(last) >= 250*time.Millisecond {
			last = time.Now()
			s.setPull(run, st)
		}
	}
	if ctx.Err() != nil {
		fail("cancelled")
		return
	}
	fail("the download ended before it finished")
}

// CancelPull stops the running download.
func (s *Service) CancelPull() (PullStatus, error) {
	s.pullMu.Lock()
	r := s.pull
	if r == nil || r.status.State != "pulling" {
		s.pullMu.Unlock()
		return PullStatus{}, ErrNoPull
	}
	s.pullMu.Unlock()
	r.cancel()
	// the goroutine reports the cancelled state; wait briefly so the answer shows it
	for i := 0; i < 50; i++ {
		if st := *s.PullStatus(); st.State != "pulling" {
			return st, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return *s.PullStatus(), nil
}
