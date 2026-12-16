package api_test

import (
	"slices"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestToolStatsEndpoint(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	n, _ := e.m.DB.SelfNode(ctx)
	acc, err := e.m.DB.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := e.m.DB.CreateAgent(ctx, store.Agent{Name: "Biscuit", Kind: "agent", NodeID: n.ID, AccountID: acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := e.m.DB.CreateSession(ctx, ag.ID)
	if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_call", []map[string]any{{"type": "tool_use", "name": "mcp__meowstro__whoami", "input": map[string]any{}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_result", []map[string]any{{"type": "tool_result", "text": "{}"}}); err != nil {
		t.Fatal(err)
	}

	var out struct {
		Days  int `json:"days"`
		Tools []struct {
			Name  string `json:"name"`
			Calls int    `json:"calls"`
			Cats  int    `json:"cats"`
		} `json:"tools"`
		NeverCalled []string `json:"never_called"`
	}
	if code := e.do("GET", "/stats/tools", nil, &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if out.Days != 30 || len(out.Tools) != 1 || out.Tools[0].Name != "whoami" || out.Tools[0].Calls != 1 || out.Tools[0].Cats != 1 {
		t.Fatalf("stats %+v", out)
	}
	if slices.Contains(out.NeverCalled, "whoami") || !slices.Contains(out.NeverCalled, "ask_user") {
		t.Fatalf("never_called %v", out.NeverCalled)
	}
	if slices.Contains(out.NeverCalled, "post_to_feed") {
		t.Fatal("hidden alias listed in never_called")
	}
	if code := e.do("GET", "/stats/tools?days=0", nil, nil); code != 400 {
		t.Fatalf("days=0 status %d", code)
	}
	if code := e.do("GET", "/stats/tools?days=366", nil, nil); code != 400 {
		t.Fatalf("days=366 status %d", code)
	}
}
