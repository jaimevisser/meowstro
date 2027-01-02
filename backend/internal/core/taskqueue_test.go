package core

import "testing"

func ids(es []*queuedTask) string {
	s := ""
	for _, e := range es {
		s += e.taskID + " "
	}
	return s
}

func TestSlotQueueRoundRobinAndLimit(t *testing.T) {
	t.Parallel()
	var q slotQueue
	// cat A queued three, cat B one after them: B must not wait behind all of A
	for _, e := range []*queuedTask{{taskID: "a1", agentID: "A"}, {taskID: "a2", agentID: "A"}, {taskID: "a3", agentID: "A"}, {taskID: "b1", agentID: "B"}} {
		q.add(e)
	}
	if got := ids(q.take(1)); got != "a1 " {
		t.Fatalf("first: %q", got)
	}
	if got := ids(q.take(1)); got != "" { // slot is taken
		t.Fatalf("over limit: %q", got)
	}
	pos, run, queued := q.positions()
	if run != 1 || queued != 3 || pos["b1"] != 1 || pos["a2"] != 2 || pos["a3"] != 3 {
		t.Fatalf("positions %v run=%d queued=%d", pos, run, queued)
	}
	q.release("a1")
	if got := ids(q.take(1)); got != "b1 " {
		t.Fatalf("round robin: %q", got)
	}
	q.release("b1")
	if got := ids(q.take(1)); got != "a2 " {
		t.Fatalf("then FIFO: %q", got)
	}
	// raising the limit starts several at once
	q.add(&queuedTask{taskID: "b2", agentID: "B"})
	if got := ids(q.take(3)); got != "b2 a3 " {
		t.Fatalf("raised: %q", got)
	}
}

func TestSlotQueueRemove(t *testing.T) {
	t.Parallel()
	var q slotQueue
	q.add(&queuedTask{taskID: "x", agentID: "A"})
	if !q.remove("x") || q.remove("x") {
		t.Fatal("remove")
	}
	if got := ids(q.take(2)); got != "" {
		t.Fatalf("%q", got)
	}
}
