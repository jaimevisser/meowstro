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

// GET /storage/usage measures each category and previews the clean-up (old backups, the merged worktree of a retired
// kitten past the grace period); POST /storage/cleanup removes exactly that; PUT /storage/settings changes keep-N and
// the grace period.
func TestStorageUsageAndCleanup(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Now())
	e := newEnvClock(t, clk)
	data := e.m.Cfg.DataDir
	for i, n := range []string{"a", "b", "c", "d", "e"} { // a newest
		p := filepath.Join(data, "meowstro.db.pre-"+n+".bak")
		if err := os.WriteFile(p, make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-time.Duration(i+1) * time.Hour)
		os.Chtimes(p, mt, mt)
	}
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID}, &pv)
	var k store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Done", "parent_id": pv.ID, "task": "say hi"}, &k)
	e.waitSettled(k.ID)
	e.must("GET", "/agents/"+k.ID, nil, &k)
	e.must("DELETE", "/agents/"+k.ID, nil, nil)

	usage := func() core.StorageUsage {
		var u core.StorageUsage
		e.must("GET", "/storage/usage", nil, &u)
		return u
	}
	u := usage()
	cats := map[string]core.StorageCategory{}
	var sum int64
	for _, c := range u.Categories {
		cats[c.Key] = c
		sum += c.Bytes
	}
	for _, key := range []string{core.StorageDB, core.StorageBackups, core.StorageRepos, core.StorageWorktrees, core.StorageScratch, core.StorageAccounts} {
		if _, ok := cats[key]; !ok {
			t.Errorf("category %s missing", key)
		}
	}
	if cats[core.StorageDB].Bytes == 0 || cats[core.StorageBackups].Bytes != 500 || cats[core.StorageWorktrees].Bytes == 0 || u.TotalBytes != sum {
		t.Fatalf("usage: %+v", u)
	}
	if u.Settings.BackupsKeep != 3 || u.Settings.WorktreeGraceHours != 24 {
		t.Fatalf("settings: %+v", u.Settings)
	}
	remove := map[string]string{}
	for _, f := range u.Plan.Backups {
		if f.Remove {
			remove[filepath.Base(f.Path)] = f.Reason
		}
	}
	if len(remove) != 2 || remove["meowstro.db.pre-d.bak"] != "older" || remove["meowstro.db.pre-e.bak"] != "older" || u.Plan.RemoveBytes != 200 {
		t.Fatalf("backup plan: %v, remove_bytes %d", remove, u.Plan.RemoveBytes)
	}
	wt := func(u core.StorageUsage) core.WorktreeStatus {
		for _, w := range u.Plan.Worktrees.Worktrees {
			if w.AgentID == k.ID {
				return w
			}
		}
		return core.WorktreeStatus{}
	}
	if w := wt(u); w.Reason != core.WorktreeGrace {
		t.Fatalf("inside the grace period: %+v", w)
	}

	if code := e.do("PUT", "/storage/settings", map[string]any{"backups_keep": 0, "worktree_grace_hours": 1}, nil); code != 400 {
		t.Fatalf("keep 0: %d", code)
	}
	var st core.StorageSettings
	e.must("PUT", "/storage/settings", map[string]any{"backups_keep": 2, "worktree_grace_hours": 1}, &st)
	if st.BackupsKeep != 2 || st.WorktreeGraceHours != 1 {
		t.Fatalf("settings: %+v", st)
	}
	clk.Advance(2 * time.Hour)
	u = usage()
	w := wt(u)
	if w.Reason != core.WorktreeEligible || u.Plan.RemoveBytes != 300+w.Bytes {
		t.Fatalf("after the grace period: %+v, remove_bytes %d", w, u.Plan.RemoveBytes)
	}

	var c core.StorageCleanup
	e.must("POST", "/storage/cleanup", nil, &c)
	if c.Backups.Backups != 3 || len(c.Worktrees.Removed) != 1 || c.Worktrees.Removed[0].AgentID != k.ID || c.BytesFreed != 300+w.Bytes {
		t.Fatalf("cleanup: %+v", c)
	}
	if exists(k.WorktreePath) || !exists(filepath.Join(data, "meowstro.db.pre-a.bak")) || !exists(filepath.Join(data, "meowstro.db.pre-b.bak")) || exists(filepath.Join(data, "meowstro.db.pre-c.bak")) {
		t.Fatal("cleanup removed the wrong things")
	}
	if u = usage(); u.Plan.RemoveBytes != 0 || cats[core.StorageDB].Bytes == 0 {
		t.Fatalf("nothing left to remove: %+v", u.Plan)
	}
	var pvAgent store.Agent
	e.must("GET", "/agents/"+pv.ID, nil, &pvAgent)
	if !exists(pvAgent.WorktreePath) && pvAgent.WorktreePath != "" {
		t.Fatal("the Purrvisor's worktree was touched")
	}
}
