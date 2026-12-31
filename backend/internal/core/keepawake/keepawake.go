// Package keepawake holds a macOS idle-sleep assertion while the node is busy.
//
// The assertion is one child process, `caffeinate -i -w <node pid>`: -i prevents idle sleep only (the display may
// still sleep), and -w makes the child exit when the node does, so a node crash never leaves the Mac pinned. The
// service takes the child when the node turns busy, keeps it through short idle gaps (Grace) and kills it once the
// node has been idle that long. A child that dies while the node is busy is started again with a growing delay.
//
// It never decides what busy means: Deps.Busy does (core derives it from running turns and tasks), and Deps.Enabled
// is the keep_awake setting. Every decision is made by Check, which holds no state outside the service; timers and
// the child's exit call it again, so nothing depends on being told that the node went idle (Recheck is the backstop).
package keepawake

import (
	"log/slog"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
)

// Timing of the service (on Deps.Clock).
const (
	Grace      = 30 * time.Second // idle this long before the child is killed
	Recheck    = 10 * time.Second // while the child runs, busy is asked again at least this often
	BackoffMin = time.Second      // delay before restarting a child that died while busy; doubles per failure
	BackoffMax = 30 * time.Second
	stableRun  = 30 * time.Second // a child that ran this long before dying does not count as a failure streak
)

// Process is a running assertion.
type Process interface {
	// Kill ends the process; it may be called more than once.
	Kill() error
	// Done is closed once the process has exited, whoever ended it.
	Done() <-chan struct{}
}

// Starter starts an assertion that lives as long as process pid does. A nil Starter makes the service inert
// (not macOS, no caffeinate binary, or a test that does not care).
type Starter func(pid int) (Process, error)

// Deps is what the service needs from the node.
type Deps struct {
	Clock   clock.Clock
	PID     int         // the process the assertion is tied to (the node)
	Start   Starter     // nil = never assert
	Busy    func() bool // is any turn or task running; called with no service lock a caller could hold
	Enabled func() bool // the keep_awake setting; nil = always on
}

// Service is the keep-awake assertion. Create it with New; Close releases it.
type Service struct {
	d      Deps
	active atomic.Bool // a child is held
	wake   chan struct{}
	stop   chan struct{}
	wg     sync.WaitGroup

	// mu serialises Check. It is taken before anything in core (Busy takes Manager.mu and the store), and nothing
	// in core takes it while holding a lock: Check is only called from timers, the poke goroutine, the child's
	// watcher and the settings handler.
	mu        sync.Mutex
	closed    bool
	proc      Process
	startedAt time.Time
	fails     int       // consecutive child deaths or failed starts while busy
	nextStart time.Time // do not start before this (backoff)
	idleSince time.Time // zero while busy; the start of the idle stretch otherwise
	graceT    clock.Timer
	retryT    clock.Timer
	recheckT  clock.Timer
}

// New builds the service and starts its poke goroutine.
func New(d Deps) *Service {
	d.Clock = clock.Or(d.Clock)
	s := &Service{d: d, wake: make(chan struct{}, 1), stop: make(chan struct{})}
	s.wg.Add(1)
	go s.pokes()
	return s
}

// Active is whether a child is currently held (GET /info and the settings answer show it as keeping_awake).
func (s *Service) Active() bool { return s.active.Load() }

// Poke asks for a Check soon. It never blocks and takes no lock, so it may be called from anywhere.
func (s *Service) Poke() {
	select {
	case s.wake <- struct{}{}:
	default: // one is already pending
	}
}

func (s *Service) pokes() {
	defer s.wg.Done()
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
			s.Check()
		}
	}
}

// Close releases the assertion and stops the service for good.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.stop)
	s.stopTimers()
	s.release("node shutting down")
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Service) stopTimers() {
	for _, t := range []*clock.Timer{&s.graceT, &s.retryT, &s.recheckT} {
		if *t != nil {
			(*t).Stop()
			*t = nil
		}
	}
}

// Check brings the assertion in line with the node: take it when busy, keep it through the grace period, release it
// after. It is idempotent and safe to call at any time.
func (s *Service) Check() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.check()
}

func (s *Service) check() {
	now := s.d.Clock.Now()
	if s.proc != nil {
		select {
		case <-s.proc.Done(): // died by itself
			ran := now.Sub(s.startedAt)
			s.proc, s.startedAt = nil, time.Time{}
			s.active.Store(false)
			slog.Warn("keep awake: caffeinate exited", "ran", ran.Round(time.Second))
			if ran >= stableRun {
				s.fails = 0
			}
			s.fail(now)
		default:
		}
	}
	enabled := s.d.Enabled == nil || s.d.Enabled()
	busy := enabled && s.d.Start != nil && s.d.Busy != nil && s.d.Busy()
	switch {
	case busy:
		s.idleSince = time.Time{}
		stop(&s.graceT)
		if s.proc == nil {
			if now.Before(s.nextStart) { // backing off
				if s.retryT == nil {
					s.retryT = s.d.Clock.AfterFunc(s.nextStart.Sub(now), s.timer(&s.retryT))
				}
			} else {
				s.take(now)
			}
		}
	case s.proc == nil:
		s.idleSince, s.fails, s.nextStart = time.Time{}, 0, time.Time{}
		stop(&s.graceT)
		stop(&s.retryT)
	case !enabled:
		s.release("keep_awake is off")
	default: // idle with a child held: wait out the grace period
		if s.idleSince.IsZero() {
			s.idleSince = now
		}
		if now.Sub(s.idleSince) >= Grace {
			s.release("idle for " + Grace.String())
		} else if s.graceT == nil {
			s.graceT = s.d.Clock.AfterFunc(Grace-now.Sub(s.idleSince), s.timer(&s.graceT))
		}
	}
	if s.proc != nil {
		if s.recheckT == nil {
			s.recheckT = s.d.Clock.AfterFunc(Recheck, s.timer(&s.recheckT))
		}
	} else {
		stop(&s.recheckT)
	}
}

// timer is the callback of one of the service's timers: it forgets the timer (it has fired), then checks.
func (s *Service) timer(slot *clock.Timer) func() {
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		*slot = nil
		if !s.closed {
			s.check()
		}
	}
}

func stop(t *clock.Timer) {
	if *t != nil {
		(*t).Stop()
		*t = nil
	}
}

// take starts the child.
func (s *Service) take(now time.Time) {
	p, err := s.d.Start(s.d.PID)
	if err != nil {
		slog.Warn("keep awake: cannot start caffeinate", "err", err)
		s.fail(now)
		if s.retryT == nil {
			s.retryT = s.d.Clock.AfterFunc(s.nextStart.Sub(now), s.timer(&s.retryT))
		}
		return
	}
	s.proc, s.startedAt = p, now
	s.active.Store(true)
	slog.Info("keep awake: holding the Mac awake (caffeinate started)", "pid", s.d.PID)
	go func() { // the child's exit is a reason to look again
		select {
		case <-p.Done():
			s.Check()
		case <-s.stop:
		}
	}()
}

// fail records a dead or failed child and sets the earliest restart time (doubling, capped).
func (s *Service) fail(now time.Time) {
	s.fails++
	delay := BackoffMin
	for i := 1; i < s.fails && delay < BackoffMax; i++ {
		delay *= 2
	}
	delay = min(delay, BackoffMax)
	s.nextStart = now.Add(delay)
}

// release kills the child.
func (s *Service) release(why string) {
	if s.proc == nil {
		return
	}
	_ = s.proc.Kill()
	s.proc, s.startedAt = nil, time.Time{}
	s.idleSince, s.fails, s.nextStart = time.Time{}, 0, time.Time{}
	s.active.Store(false)
	stop(&s.graceT)
	slog.Info("keep awake: released (caffeinate stopped)", "why", why)
}

// Caffeinate is the real Starter on macOS: `caffeinate -i -w <pid>`. It returns nil elsewhere, and when
// /usr/bin/caffeinate is missing, which leaves the service inert.
func Caffeinate() Starter {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return caffeinateAt("/usr/bin/caffeinate")
}

func caffeinateAt(bin string) Starter {
	if _, err := exec.LookPath(bin); err != nil {
		return nil
	}
	return func(pid int) (Process, error) {
		cmd := exec.Command(bin, "-i", "-w", strconv.Itoa(pid))
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		p := &osProcess{cmd: cmd, done: make(chan struct{})}
		go func() { _ = cmd.Wait(); close(p.done) }() // reaps it
		return p, nil
	}
}

type osProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *osProcess) Kill() error           { return p.cmd.Process.Kill() }
func (p *osProcess) Done() <-chan struct{} { return p.done }
