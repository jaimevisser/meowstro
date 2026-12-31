package clock

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Fake is a Clock that only moves when a test calls Advance (or Set). Timers, tickers and AfterFuncs fire in
// deadline order as Advance passes them; an AfterFunc runs in its own goroutine like the real one, and a
// channel tick is dropped when the previous one was not read yet (as with time.Ticker).
//
// Wait for the code under test to arm its timer before advancing (WaitArmed), otherwise the timer is created
// after the jump and still waits its full duration.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	seq     int
	timers  map[*fakeTimer]bool // armed timers
	changed chan struct{}       // closed (and replaced) whenever the set of armed timers grows
}

// NewFake returns a fake clock that reads start until advanced.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start, timers: map[*fakeTimer]bool{}, changed: make(chan struct{})}
}

type fakeTimer struct {
	f      *Fake
	when   time.Time
	seq    int           // creation order breaks deadline ties
	dur    time.Duration // the duration it was last armed with
	period time.Duration
	ch     chan time.Time
	fn     func()
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *Fake) Since(t time.Time) time.Duration { return f.Now().Sub(t) }

func (f *Fake) After(d time.Duration) <-chan time.Time { return f.NewTimer(d).C() }

func (f *Fake) NewTimer(d time.Duration) Timer {
	return f.arm(&fakeTimer{f: f, ch: make(chan time.Time, 1)}, d)
}

func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive interval for NewTicker")
	}
	return fakeTicker{f.arm(&fakeTimer{f: f, ch: make(chan time.Time, 1), period: d}, d)}
}

type fakeTicker struct{ t *fakeTimer }

func (k fakeTicker) C() <-chan time.Time { return k.t.ch }
func (k fakeTicker) Stop()               { k.t.Stop() }

func (f *Fake) AfterFunc(d time.Duration, fn func()) Timer {
	return f.arm(&fakeTimer{f: f, fn: fn}, d)
}

// arm schedules t d from now; a non-positive d fires it at once.
func (f *Fake) arm(t *fakeTimer, d time.Duration) *fakeTimer {
	f.mu.Lock()
	f.seq++
	t.seq = f.seq
	t.when = f.now.Add(d)
	t.dur = d
	f.timers[t] = true
	close(f.changed)
	f.changed = make(chan struct{})
	due := d <= 0
	f.mu.Unlock()
	if due {
		f.Advance(0)
	}
	return t
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	armed := t.f.timers[t]
	delete(t.f.timers, t)
	return armed
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.f.mu.Lock()
	armed := t.f.timers[t]
	delete(t.f.timers, t)
	if t.period > 0 {
		t.period = d
	}
	t.f.mu.Unlock()
	t.f.arm(t, d)
	return armed
}

// Advance moves the clock forward by d, firing every timer whose deadline it passes, earliest first.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	target := f.now.Add(d)
	f.mu.Unlock()
	f.advanceTo(target)
}

// Set moves the clock to t (never backwards), firing what falls due on the way.
func (f *Fake) Set(t time.Time) { f.advanceTo(t) }

func (f *Fake) advanceTo(target time.Time) {
	for {
		f.mu.Lock()
		var next *fakeTimer
		for t := range f.timers {
			if t.when.After(target) {
				continue
			}
			if next == nil || t.when.Before(next.when) || (t.when.Equal(next.when) && t.seq < next.seq) {
				next = t
			}
		}
		if next == nil {
			if target.After(f.now) {
				f.now = target
			}
			f.mu.Unlock()
			return
		}
		if next.when.After(f.now) {
			f.now = next.when
		}
		now := f.now
		if next.period > 0 {
			next.when = next.when.Add(next.period)
		} else {
			delete(f.timers, next)
		}
		f.mu.Unlock()
		if next.fn != nil {
			go next.fn()
		} else {
			select {
			case next.ch <- now:
			default:
			}
		}
	}
}

// Pending is the number of armed timers, tickers and AfterFuncs.
func (f *Fake) Pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.timers)
}

// Deadlines lists how far each armed timer is from now, soonest first (for failure messages).
func (f *Fake) Deadlines() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []time.Duration
	for t := range f.timers {
		out = append(out, t.when.Sub(f.now))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// WaitTimer waits (in real time, up to timeout) until a timer armed with duration d is pending: the timer the code
// under test is about to wait on, so that a following Advance(d) fires it.
func (f *Fake) WaitTimer(d, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		f.mu.Lock()
		ch := f.changed
		for t := range f.timers {
			if t.dur == d {
				f.mu.Unlock()
				return nil
			}
		}
		f.mu.Unlock()
		select {
		case <-ch:
		case <-deadline.C:
			return fmt.Errorf("clock: no %s timer armed after %s (due in: %v)", d, timeout, f.Deadlines())
		}
	}
}

// WaitArmed waits (in real time, up to timeout) until at least n timers are armed: read Pending() before the code
// under test arms its timer, then WaitArmed(before+1) so that the following Advance is sure to fire it.
func (f *Fake) WaitArmed(n int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		f.mu.Lock()
		armed := len(f.timers)
		ch := f.changed
		f.mu.Unlock()
		if armed >= n {
			return nil
		}
		select {
		case <-ch:
		case <-deadline.C:
			return fmt.Errorf("clock: %d of %d timers armed after %s (due in: %v)", f.Pending(), n, timeout, f.Deadlines())
		}
	}
}
