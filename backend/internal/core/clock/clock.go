// Package clock is the node's injectable time source for timers and timeouts that tests need to control
// (task wake-ups, ask timeouts, boop schedules, retries, grace periods). Production code uses Real(); tests
// pass a *Fake to core.Config.Clock and move it with Advance instead of sleeping.
//
// Only code whose timing a test depends on goes through a Clock. Timestamps written to the store (store.Now,
// except usage samples: store.DB.Clock) and log times stay on the wall clock.
package clock

import "time"

// Clock is the subset of package time the node schedules with.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	// After is time.After.
	After(d time.Duration) <-chan time.Time
	// NewTimer is time.NewTimer.
	NewTimer(d time.Duration) Timer
	// NewTicker is time.NewTicker.
	NewTicker(d time.Duration) Ticker
	// AfterFunc is time.AfterFunc: f runs in its own goroutine. The Timer's C is nil.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a *time.Timer behind an interface (C is a method).
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

// Ticker is a *time.Ticker behind an interface (C is a method).
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Real is the wall clock (package time).
func Real() Clock { return realClock{} }

// Or returns c, or the wall clock when c is nil (the zero value of a Config field).
func Or(c Clock) Clock {
	if c == nil {
		return Real()
	}
	return c
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) Since(t time.Time) time.Duration        { return time.Since(t) }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
func (realClock) NewTimer(d time.Duration) Timer         { return realTimer{time.NewTimer(d)} }
func (realClock) NewTicker(d time.Duration) Ticker       { return realTicker{time.NewTicker(d)} }
func (realClock) AfterFunc(d time.Duration, f func()) Timer {
	return realTimer{time.AfterFunc(d, f)}
}

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time        { return r.t.C }
func (r realTimer) Stop() bool                 { return r.t.Stop() }
func (r realTimer) Reset(d time.Duration) bool { return r.t.Reset(d) }

type realTicker struct{ t *time.Ticker }

func (r realTicker) C() <-chan time.Time { return r.t.C }
func (r realTicker) Stop()               { r.t.Stop() }
