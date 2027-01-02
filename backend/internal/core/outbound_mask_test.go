package core

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const maskTestVal = "MASK-GAP-SECRET-VALUE-91ab"

func maskTestCat(t *testing.T) (*Manager, store.Agent, store.Project) {
	t.Helper()
	m := testManager(t)
	ctx := context.Background()
	p, err := m.DB.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	name := "GAP_KEY"
	if _, err := m.Vault.Create(ctx, p.ID, vault.Input{Name: &name, Value: ptr(maskTestVal)}); err != nil {
		t.Fatal(err)
	}
	acc, err := m.DB.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.DB.CreateAgent(ctx, store.Agent{Name: "k", Kind: "agent", NodeID: m.NodeID, AccountID: acc.ID, ProjectID: p.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	return m, a, p
}

// A value that straddles the 8000-char cut of a stored tool result: masked before the cut, so not even its start stays.
func TestToolResultMaskedBeforeCut(t *testing.T) {
	t.Parallel()
	m, a, _ := maskTestCat(t)
	text := strings.Repeat("x", toolResultMax-10) + maskTestVal + " tail"
	m.addToolResult(context.Background(), a, text)
	for _, frag := range []string{maskTestVal, maskTestVal[:8]} {
		if hits := tablesWith(t, m, frag); len(hits) > 0 {
			t.Errorf("%q stored in %v", frag, hits)
		}
	}
	if hits := tablesWith(t, m, "‹secret:"); len(hits) == 0 { // the marker itself may be cut
		t.Error("marker not stored")
	}
}

// Live terminal output: a whole value, a value split over two reads, and output that only looks like a start.
func TestPTYOutMasksWholeAndSplit(t *testing.T) {
	t.Parallel()
	m, a, _ := maskTestCat(t)
	ctx := context.Background()
	const marker = "‹secret:GAP_KEY›"
	m.mu.Lock()
	m.ptyMask["t1"] = ShellMask{Project: vault.Project(a)}
	m.ptyMask["login"] = ShellMask{None: true}
	m.mu.Unlock()

	o := m.PTYOut(ctx, "t1")
	if got := string(o.Push([]byte("key=" + maskTestVal + "\r\n"))); got != "key="+marker+"\r\n" {
		t.Errorf("whole: %q", got)
	}

	o = m.PTYOut(ctx, "t1")
	half := len(maskTestVal) / 2
	got := string(o.Push([]byte("key=" + maskTestVal[:half])))
	got += string(o.Push([]byte(maskTestVal[half:] + " done")))
	if got != "key="+marker+" done" {
		t.Errorf("split: %q", got)
	}

	// a tail that turns out not to be a value is released with the next read
	o = m.PTYOut(ctx, "t1")
	got = string(o.Push([]byte("a " + maskTestVal[:5])))
	got += string(o.Push([]byte("zzz")))
	if got != "a "+maskTestVal[:5]+"zzz" {
		t.Errorf("false start: %q", got)
	}

	// an unregistered shell still gets the global secrets; a login shell is not masked
	if got := string(m.PTYOut(ctx, "login").Push([]byte(maskTestVal))); got != maskTestVal {
		t.Errorf("login shell: %q", got)
	}
}

// A mid-turn rider reaches the provider masked, as its stored row is.
func TestMidTurnRiderMasked(t *testing.T) {
	t.Parallel()
	m, a, _ := maskTestCat(t)
	r := m.runnerFor(a.ID)
	r.mu.Lock()
	r.running = true
	r.queue = append(r.queue, queuedPrompt{text: "x", midTurn: "Message: the key is " + maskTestVal})
	r.mu.Unlock()
	got := m.TakeMidTurn(context.Background(), a.ID)
	if len(got) != 1 || strings.Contains(got[0], maskTestVal) || !strings.Contains(got[0], "‹secret:GAP_KEY›") {
		t.Errorf("rider: %q", got)
	}
}
