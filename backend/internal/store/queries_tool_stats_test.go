package store

import (
	"context"
	"testing"
)

func TestToolStatsWindowAndPairing(t *testing.T) {
	t.Parallel()
	db, n, a, p := setup(t)
	ctx := context.Background()
	kitten, err := db.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateAgent(ctx, Agent{Name: "Pixel", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	s1, _ := db.CreateSession(ctx, kitten.ID)
	s2, _ := db.CreateSession(ctx, other.ID)
	call := func(session, name string) Message {
		m, err := db.AddMessage(ctx, session, "tool_call", []map[string]any{{"type": "tool_use", "name": name, "input": map[string]any{}}})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	result := func(session, text string) {
		if _, err := db.AddMessage(ctx, session, "tool_result", []map[string]any{{"type": "tool_result", "text": text}}); err != nil {
			t.Fatal(err)
		}
	}
	call(s1.ID, "mcp__meowstro__whoami")
	result(s1.ID, "xxxx")
	call(s1.ID, "mcp__meowstro__whoami")
	result(s1.ID, "yy")
	call(s1.ID, "Bash") // no result: counts as 0 chars
	call(s2.ID, "whoami")
	result(s2.ID, "abcdef")
	old := call(s2.ID, "old_tool")
	result(s2.ID, "zzzzzzzzzz")
	if _, err := db.ExecContext(ctx, `UPDATE message SET created_at = ? WHERE id = ?`, Now()-40*24*3600*1000, old.ID); err != nil {
		t.Fatal(err)
	}

	got, err := db.ToolStats(ctx, Now()-30*24*3600*1000, ToolStatsFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ToolStat{}
	for _, ts := range got {
		byName[ts.Name] = ts
	}
	if w := byName["whoami"]; w.Calls != 3 || w.Cats != 2 || w.AvgResultChars != 4 || w.MaxResultChars != 6 {
		t.Fatalf("whoami %+v", w)
	}
	if b := byName["Bash"]; b.Calls != 1 || b.AvgResultChars != 0 || b.Cats != 1 {
		t.Fatalf("Bash %+v", b)
	}
	if _, ok := byName["old_tool"]; ok {
		t.Fatalf("call outside the window counted: %+v", got)
	}
	if got[0].Name != "whoami" {
		t.Fatalf("not sorted by calls: %+v", got)
	}
}
