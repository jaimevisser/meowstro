package api_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The janitor retires a finished kitten whose work is all in main, and flags (and tells its Purrvisor about, once)
// a done kitten with unlanded commits. Nothing waits: the node clock is fake and the sweep is called directly.
func TestJanitorRetiresAndFlags(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	e := newEnvClock(t, clk)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool spawn_agent {"project":"p1","task":"say hi","name":"Tidy","enabled_toys":[]}`}, &pv)
	var tidy store.Agent
	e.waitOn("Tidy idle with a worktree", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		for _, k := range kids {
			if k.Name == "Tidy" {
				e.must("GET", "/agents/"+k.ID, nil, &tidy)
				return tidy.Status == "idle" && tidy.WorktreePath != ""
			}
		}
		return false
	})
	e.waitSettled(pv.ID)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool spawn_agent {"project":"p1","task":"say hi","name":"Messy","enabled_toys":[]}`}, nil)
	var messy store.Agent
	e.waitOn("Messy idle with a worktree", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		for _, k := range kids {
			if k.Name == "Messy" {
				e.must("GET", "/agents/"+k.ID, nil, &messy)
				return messy.Status == "idle" && messy.WorktreePath != ""
			}
		}
		return false
	})
	// Messy has a commit that is not in main, and reports done.
	if err := os.WriteFile(filepath.Join(messy.WorktreePath, "work.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "work"}} {
		eventually(t, "git "+args[len(args)-1], func() bool { // the node's own git refresh may hold the index lock
			return exec.Command("git", append([]string{"-C", messy.WorktreePath}, args...)...).Run() == nil
		})
	}
	// the kitten reports done (the status is set directly: the report_done turn races its own end-of-turn status)
	e.waitSettled(messy.ID)
	e.waitSettled(pv.ID)

	e.m.SweepFinished(ctx) // starts the countdowns
	clk.Advance(31 * time.Minute)
	e.m.SweepFinished(ctx)
	var got store.Agent
	got = store.Agent{}
	e.must("GET", "/agents/"+tidy.ID, nil, &got)
	if got.EndedAt == 0 {
		t.Fatalf("a clean idle kitten should have been retired: %+v", got)
	}
	e.waitTranscript(pv.ID, "Tidy finished and everything it did is in the default branch")
	got = store.Agent{}
	e.must("GET", "/agents/"+messy.ID, nil, &got)
	if got.EndedAt != 0 || got.ReadyToLand {
		t.Fatalf("a kitten with unlanded commits must not be retired nor flagged after 31 min: %+v", got)
	}
	got = store.Agent{}
	if code := e.do("GET", "/agents/"+pv.ID, nil, &got); code != 200 || got.EndedAt != 0 {
		t.Fatalf("a Purrvisor is never retired: %d %+v", code, got)
	}

	clk.Advance(6 * time.Hour)
	// the kitten reports done only now: advancing the fake clock fires timers that may reset a status set earlier
	if err := e.m.DB.SetAgentStatus(ctx, messy.ID, "done", "committed"); err != nil {
		t.Fatal(err)
	}
	e.m.SweepFinished(ctx)
	got = store.Agent{}
	e.must("GET", "/agents/"+messy.ID, nil, &got)
	if got.EndedAt != 0 || !got.ReadyToLand {
		t.Fatalf("expected a ready-to-land flag, still active: %+v", got)
	}
	e.waitTranscript(pv.ID, "Messy has been done for a while with unlanded commits")
	e.waitSettled(pv.ID)
	before := strings.Count(e.transcript(pv.ID), "Messy has been done for a while")
	e.m.SweepFinished(ctx)
	e.waitSettled(pv.ID)
	if n := strings.Count(e.transcript(pv.ID), "Messy has been done for a while"); n != before {
		t.Fatalf("the Purrvisor must be told once: %d mentions, then %d", before, n)
	}

	// it works again: the flag goes
	e.must("POST", "/agents/"+messy.ID+"/messages", map[string]string{"text": "say more"}, nil)
	e.waitOn("Messy working again", func() bool { return e.status(messy.ID) != "done" })
	e.waitSettled(messy.ID)
	e.m.SweepFinished(ctx)
	if e.m.ReadyToLand(messy.ID) {
		t.Fatal("the flag must clear once the kitten works again")
	}
}
