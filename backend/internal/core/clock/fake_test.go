package clock

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestFakeTimersFireInOrder(t *testing.T) {
	start := time.Unix(1000, 0)
	f := NewFake(start)
	t2 := f.NewTimer(2 * time.Second)
	t1 := f.After(time.Second)
	var ran atomic.Int32
	done := make(chan struct{})
	f.AfterFunc(1500*time.Millisecond, func() { ran.Add(1); close(done) })

	f.Advance(999 * time.Millisecond)
	select {
	case <-t1:
		t.Fatal("fired early")
	default:
	}
	f.Advance(time.Millisecond)
	if got := <-t1; !got.Equal(start.Add(time.Second)) {
		t.Fatalf("t1 fired at %v", got)
	}
	f.Advance(time.Second)
	<-done
	if got := <-t2.C(); !got.Equal(start.Add(2 * time.Second)) {
		t.Fatalf("t2 fired at %v", got)
	}
	if ran.Load() != 1 || f.Pending() != 0 || !f.Now().Equal(start.Add(2*time.Second)) {
		t.Fatalf("ran %d pending %d now %v", ran.Load(), f.Pending(), f.Now())
	}
}

func TestFakeStopResetTicker(t *testing.T) {
	f := NewFake(time.Unix(0, 0))
	tm := f.NewTimer(time.Second)
	if !tm.Stop() || tm.Stop() {
		t.Fatal("Stop reports armed once")
	}
	f.Advance(time.Hour)
	select {
	case <-tm.C():
		t.Fatal("stopped timer fired")
	default:
	}
	tm.Reset(time.Second)
	f.Advance(time.Second)
	<-tm.C()

	tk := f.NewTicker(time.Second)
	f.Advance(time.Second)
	<-tk.C()
	f.Advance(3 * time.Second) // ticks while nobody reads are dropped, one stays buffered
	<-tk.C()
	select {
	case <-tk.C():
		t.Fatal("more than one buffered tick")
	default:
	}
	tk.Stop()
	if f.Pending() != 0 {
		t.Fatalf("pending %d", f.Pending())
	}
}

func TestFakeWaitArmed(t *testing.T) {
	f := NewFake(time.Unix(0, 0))
	if err := f.WaitArmed(1, 20*time.Millisecond); err == nil {
		t.Fatal("no timer armed, want a timeout")
	}
	go func() {
		time.Sleep(10 * time.Millisecond)
		f.NewTimer(500 * time.Millisecond)
	}()
	if err := f.WaitArmed(1, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := f.WaitTimer(500*time.Millisecond, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := f.WaitTimer(time.Second, 20*time.Millisecond); err == nil {
		t.Fatal("no 1s timer, want a timeout")
	}
	f.NewTimer(0) // a non-positive duration fires at once
	if f.Pending() != 1 {
		t.Fatalf("pending %d", f.Pending())
	}
}
