package api_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// GET /storage/worktrees reports every worktree under <data>/work with why it stays; a sweep removes only the
// retired kitten whose (empty) branch is in main, past the grace period. The clock is fake; the sweep is called
// directly (the periodic loop is off in tests).
func TestStorageWorktreesReportAndSweep(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Now())
	e := newEnvClock(t, clk)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID}, &pv)
	spawn := func(name string) store.Agent {
		var k store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": name, "parent_id": pv.ID, "task": "say hi"}, &k)
		e.waitSettled(k.ID)
		e.must("GET", "/agents/"+k.ID, nil, &k)
		if k.WorktreePath == "" {
			t.Fatalf("%s has no worktree", name)
		}
		return k
	}
	done, keep := spawn("Done"), spawn("Keep")
	// Keep has a commit that is not in main
	if err := os.WriteFile(filepath.Join(keep.WorktreePath, "w.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "w"}} {
		eventually(t, "git "+args[len(args)-1], func() bool { // the node's own git refresh may hold the index lock
			return exec.Command("git", append([]string{"-C", keep.WorktreePath}, args...)...).Run() == nil
		})
	}
	for _, k := range []store.Agent{done, keep} {
		e.must("DELETE", "/agents/"+k.ID, nil, nil)
	}

	report := func() (core.WorktreeReport, map[string]core.WorktreeStatus) {
		var rep core.WorktreeReport
		e.must("GET", "/storage/worktrees", nil, &rep)
		by := map[string]core.WorktreeStatus{}
		for _, w := range rep.Worktrees {
			by[w.AgentID] = w
		}
		return rep, by
	}
	rep, by := report()
	if rep.GraceHours != 24 || rep.LastSweep != nil {
		t.Fatalf("report: %+v", rep)
	}
	if by[done.ID].Reason != core.WorktreeGrace || by[keep.ID].Reason != core.WorktreeUnmerged || by[keep.ID].Bytes == 0 {
		t.Fatalf("before the grace period: %+v / %+v", by[done.ID], by[keep.ID])
	}
	if pvw := by[pv.ID]; pvw.Reason != core.WorktreePurrvisor && pvw.Path != "" {
		t.Fatalf("purrvisor: %+v", pvw)
	}

	clk.Advance(25 * time.Hour)
	if _, by = report(); by[done.ID].Reason != core.WorktreeEligible {
		t.Fatalf("after the grace period: %+v", by[done.ID])
	}
	e.m.SweepWorktrees(t.Context())
	rep, by = report()
	if rep.LastSweep == nil || len(rep.LastSweep.Removed) != 1 || rep.LastSweep.Removed[0].AgentID != done.ID {
		t.Fatalf("last sweep: %+v", rep.LastSweep)
	}
	if _, ok := by[done.ID]; ok || exists(done.WorktreePath) {
		t.Fatal("the merged worktree should be gone")
	}
	if by[keep.ID].Reason != core.WorktreeUnmerged || !exists(keep.WorktreePath) {
		t.Fatalf("the unmerged worktree stays: %+v", by[keep.ID])
	}
}
