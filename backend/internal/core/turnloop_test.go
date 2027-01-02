package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// waitMessage waits for a transcript message containing part; ch must be subscribed before the cause.
func waitMessage(ch <-chan store.Event, part string) {
	for e := range ch {
		if e.Type == "message.created" && strings.Contains(string(e.Payload), part) {
			return
		}
	}
}

func replied(t *testing.T, m *Manager, agentID, text string) bool {
	t.Helper()
	msgs, err := m.DB.ListMessages(context.Background(), agentID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range msgs {
		if msg.Role == "assistant" && strings.Contains(string(msg.Content), text) {
			return true
		}
	}
	return false
}

// turnCat is a Purrvisor on a fake account that can run turns.
func turnCat(t *testing.T) (*Manager, store.Agent) {
	t.Helper()
	m := testManager(t)
	t.Cleanup(m.Close)
	ctx := context.Background()
	acc, err := m.NewAccount(ctx, store.Account{Provider: "fake", Label: "f"}, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.DB.CreateAgent(ctx, store.Agent{Name: "p", Kind: "purrvisor", NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	return m, a
}

// A message that arrives just as the turn loop is about to run a queued /new (new_self) is not cancelled by it.
func TestMessageDuringQueuedNewIsNotLost(t *testing.T) {
	t.Parallel()
	m, a := turnCat(t)
	ctx := context.Background()
	dir := t.TempDir()
	first, late := filepath.Join(dir, "first"), filepath.Join(dir, "late")
	m.selfCmdHook = func() {
		if err := m.Send(ctx, a.ID, "await "+late+"\nsay late reply", "user"); err != nil {
			t.Error(err)
		}
	}
	ch, unsubscribe := m.Bus.Subscribe()
	defer unsubscribe()
	if err := m.Send(ctx, a.ID, "await "+first, "user"); err != nil {
		t.Fatal(err)
	}
	if err := m.QueueSelfCommand(ctx, a.ID, "/new"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitMessage(ch, "Started a new session.")
	if err := os.WriteFile(late, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.turns.Wait()
	if !replied(t, m, a.ID, "late reply") {
		t.Fatal("the message sent while /new was about to run got no turn")
	}
}

// Cancel ends the turn it cancelled; it does not wait for, or abandon, the turn of a message sent meanwhile.
func TestCancelLeavesTheNextTurnRunning(t *testing.T) {
	t.Parallel()
	m, a := turnCat(t)
	ctx := context.Background()
	dir := t.TempDir()
	next := filepath.Join(dir, "next")
	m.cancelHook = func() {
		if err := m.Send(ctx, a.ID, "await "+next+"\nsay next reply", "user"); err != nil {
			t.Error(err)
		}
	}
	ch, unsubscribe := m.Bus.Subscribe()
	defer unsubscribe()
	if err := m.Send(ctx, a.ID, "say started\nawait "+filepath.Join(dir, "never"), "user"); err != nil {
		t.Fatal(err)
	}
	waitMessage(ch, `"started"`)
	m.Cancel(a.ID)
	if !m.loopBusy(a.ID) {
		t.Fatal("Cancel abandoned the turn of the next message: the cat looks idle while it runs")
	}
	if err := os.WriteFile(next, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.turns.Wait()
	if !replied(t, m, a.ID, "next reply") {
		t.Fatal("no reply to the next message")
	}
}
