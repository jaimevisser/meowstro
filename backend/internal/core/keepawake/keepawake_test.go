package keepawake

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
)

const wait = 5 * time.Second

// fakeProc is a child process: Kill and Exit both end it.
type fakeProc struct {
	once   sync.Once
	done   chan struct{}
	killed atomic.Bool
}

func (p *fakeProc) Kill() error           { p.killed.Store(true); p.Exit(); return nil }
func (p *fakeProc) Exit()                 { p.once.Do(func() { close(p.done) }) }
func (p *fakeProc) Done() <-chan struct{} { return p.done }

// harness wires a Service to a fake clock, a fake process starter and a switchable busy/enabled state.
type harness struct {
	t       *testing.T
	clk     *clock.Fake
	svc     *Service
	busy    atomic.Bool
	enabled atomic.Bool
	failN   atomic.Int32 // the next N starts fail
	mu      sync.Mutex
	procs   []*fakeProc
	pids    []int
	started chan *fakeProc
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, clk: clock.NewFake(time.Unix(1_700_000_000, 0)), started: make(chan *fakeProc, 16)}
	h.enabled.Store(true)
	h.svc = New(Deps{
		Clock: h.clk, PID: 4242,
		Start: func(pid int) (Process, error) {
			if h.failN.Load() > 0 {
				h.failN.Add(-1)
				return nil, errors.New("exec failed")
			}
			p := &fakeProc{done: make(chan struct{})}
			h.mu.Lock()
			h.procs = append(h.procs, p)
			h.pids = append(h.pids, pid)
			h.mu.Unlock()
			h.started <- p
			return p, nil
		},
		Busy:    h.busy.Load,
		Enabled: h.enabled.Load,
	})
	t.Cleanup(h.svc.Close)
	return h
}

func (h *harness) nextStart() *fakeProc {
	h.t.Helper()
	select {
	case p := <-h.started:
		return p
	case <-time.After(wait):
		h.t.Fatal("no child was started")
		return nil
	}
}

func (h *harness) noStart() {
	h.t.Helper()
	select {
	case <-h.started:
		h.t.Fatal("a child was started")
	default:
	}
}

func waitDone(t *testing.T, p *fakeProc, what string) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(wait):
		t.Fatal(what)
	}
}

func TestBusyTakesTheAssertion(t *testing.T) {
	h := newHarness(t)
	h.svc.Check()
	h.noStart() // idle: nothing held
	if h.svc.Active() {
		t.Fatal("active while idle")
	}
	h.busy.Store(true)
	h.svc.Check()
	h.nextStart()
	if !h.svc.Active() {
		t.Fatal("not active while busy")
	}
	if h.pids[0] != 4242 {
		t.Fatalf("child tied to pid %d, want the node's 4242", h.pids[0])
	}
	h.svc.Check() // busy again: still one child
	h.noStart()
}

func TestPokeChecksInTheBackground(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Poke()
	h.nextStart() // the poke goroutine took the assertion
}

func TestIdleWithinGraceKeepsTheAssertion(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()

	h.busy.Store(false)
	h.svc.Check()
	if err := h.clk.WaitTimer(Grace, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(Grace - time.Second)
	h.svc.Check()
	if !h.svc.Active() || p.killed.Load() {
		t.Fatal("released inside the grace period")
	}

	h.busy.Store(true) // the next turn starts in the gap
	h.svc.Check()
	h.clk.Advance(2 * Grace) // the old grace timer was cancelled: nothing fires
	h.svc.Check()
	if p.killed.Load() || !h.svc.Active() {
		t.Fatal("released although the node became busy again")
	}
	h.noStart()
}

func TestIdlePastGraceReleases(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()

	h.busy.Store(false)
	h.svc.Check()
	if err := h.clk.WaitTimer(Grace, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(Grace)
	waitDone(t, p, "the child was not killed after the grace period")
	if !p.killed.Load() {
		t.Fatal("the child exited but was not killed by the service")
	}
	h.svc.Check()
	if h.svc.Active() {
		t.Fatal("still active after release")
	}
	h.noStart()

	h.busy.Store(true) // and it can be taken again
	h.svc.Check()
	h.nextStart()
}

func TestChildDyingWhileBusyIsRestarted(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()

	p.Exit() // caffeinate died on its own; the service's watcher notices
	if err := h.clk.WaitTimer(BackoffMin, wait); err != nil {
		t.Fatal(err)
	}
	if h.svc.Active() {
		t.Fatal("active with a dead child")
	}
	h.noStart() // not before the backoff
	h.clk.Advance(BackoffMin)
	p2 := h.nextStart()
	if p2 == p || !h.svc.Active() {
		t.Fatal("no fresh child after the backoff")
	}

	p2.Exit() // dying straight away again doubles the delay
	if err := h.clk.WaitTimer(2*BackoffMin, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(2 * BackoffMin)
	h.nextStart()
}

func TestFailedStartIsRetriedWithBackoff(t *testing.T) {
	h := newHarness(t)
	h.failN.Store(1)
	h.busy.Store(true)
	h.svc.Check()
	if h.svc.Active() {
		t.Fatal("active although the start failed")
	}
	if err := h.clk.WaitTimer(BackoffMin, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(BackoffMin)
	h.nextStart()
}

func TestChildDyingWhileIdleIsNotRestarted(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()
	h.busy.Store(false)
	p.Exit()
	h.svc.Check() // sees the dead child; idle, so no restart is scheduled
	if h.svc.Active() {
		t.Fatal("active with a dead child")
	}
	h.clk.Advance(Grace)
	h.noStart()
}

func TestOptOutNeverAsserts(t *testing.T) {
	h := newHarness(t)
	h.enabled.Store(false)
	h.busy.Store(true)
	h.svc.Check()
	h.noStart()
	if h.svc.Active() {
		t.Fatal("asserted with keep_awake off")
	}
}

func TestTurningItOffReleasesAtOnce(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()
	h.enabled.Store(false)
	h.svc.Check() // no grace period: the user asked for it
	if !p.killed.Load() || h.svc.Active() {
		t.Fatal("not released after keep_awake was turned off")
	}
}

func TestCloseKillsTheChild(t *testing.T) {
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()
	h.svc.Close()
	waitDone(t, p, "the child survived Close")
	if !p.killed.Load() || h.svc.Active() {
		t.Fatal("Close did not release the assertion")
	}
	h.svc.Check() // a closed service never asserts again
	h.noStart()
}

func TestRecheckReleasesWithoutAnyPoke(t *testing.T) {
	// Nothing tells the service that the node went idle (a missed event): the recheck timer finds out and the
	// grace period then runs out.
	h := newHarness(t)
	h.busy.Store(true)
	h.svc.Check()
	p := h.nextStart()
	h.busy.Store(false)
	if err := h.clk.WaitTimer(Recheck, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(Recheck) // recheck: idle starts now, grace timer armed
	if err := h.clk.WaitTimer(Grace, wait); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(Grace)
	waitDone(t, p, "never released")
}

func TestNoStarterIsInert(t *testing.T) {
	s := New(Deps{Clock: clock.NewFake(time.Unix(0, 0)), Busy: func() bool { return true }})
	defer s.Close()
	s.Check()
	if s.Active() {
		t.Fatal("asserted without a starter")
	}
}

func TestRealProcessStarterKillsAndReaps(t *testing.T) {
	// The real starter runs `<bin> -i -w <pid>`; a script stands in for caffeinate and records its arguments.
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "fakecaffeinate")
	script := "#!/bin/sh\necho \"$@\" > '" + args + "'\nexec sleep 300\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	start := caffeinateAt(bin)
	if start == nil {
		t.Fatal("starter is nil for an existing binary")
	}
	p, err := start(4242)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
		t.Fatal("the child exited by itself")
	default:
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	waitDone2(t, p)
	if caffeinateAt(filepath.Join(dir, "missing")) != nil {
		t.Fatal("a missing binary must give an inert (nil) starter")
	}
}

func waitDone2(t *testing.T, p Process) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(wait):
		t.Fatal("the killed child was never reaped")
	}
}
