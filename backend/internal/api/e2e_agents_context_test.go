package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAgentContextLayers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	claude, err := e.m.NewAccount(ctx, store.Account{Provider: "claude", Label: "Claude test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	copilot, err := e.m.NewAccount(ctx, store.Account{Provider: "copilot", Label: "Copilot test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "ctx"}, &proj)
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"context": "PROJECT RULES"}, nil)

	var kit, cop store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": claude.ID, "context": "ROLE TEXT"}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": copilot.ID}, &cop)
	if kit.WorktreePath == "" {
		t.Fatal("setup: no worktree")
	}
	big := strings.Repeat("é", 40000) // 80000 bytes: over the 64KB cap
	must := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must(filepath.Join(kit.WorktreePath, "AGENTS.md"), big)
	secret := filepath.Join(t.TempDir(), "secret")
	must(secret, "TOKEN=hunter2")
	if err := os.Symlink(secret, filepath.Join(kit.WorktreePath, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	// the claude process runs in the worktree, so its memory dir is keyed on that path
	home, err := e.m.AccountHome(ctx, claude.ID)
	if err != nil {
		t.Fatal(err)
	}
	// ... but Claude keys memory of a worktree on the repo's git common dir (shared by all cats of the project)
	gitRoot := func(wt string) string {
		out, err := exec.Command("git", "-C", wt, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	memDir := filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(gitRoot(kit.WorktreePath)), "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	must(filepath.Join(memDir, "notes.md"), "a note")
	must(filepath.Join(memDir, "MEMORY.md"), "the index")
	copHome, _ := e.m.AccountHome(ctx, copilot.ID)
	copMem := filepath.Join(copHome, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(cop.WorktreePath), "memory")
	os.MkdirAll(copMem, 0o755)
	must(filepath.Join(copMem, "MEMORY.md"), "not for copilot")

	var v core.ContextView
	e.must("GET", "/agents/"+kit.ID+"/context", nil, &v)
	byID := map[string]core.ContextLayer{}
	var ids []string
	total := 0
	for _, l := range v.Layers {
		byID[l.ID] = l
		ids = append(ids, l.ID)
		total += l.Bytes
	}
	if v.TotalBytes != total || v.EstTokens != total/4 {
		t.Fatalf("totals %d/%d for %d bytes", v.TotalBytes, v.EstTokens, total)
	}
	if want := []string{"base", "role", "project:" + proj.ID, "repo_file:AGENTS.md", "provider_memory:MEMORY.md", "provider_memory:notes.md"}; strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("layers %v, want %v", ids, want)
	}
	if base := byID["base"]; base.Kind != "node" || base.Delivery != "every turn" || !strings.HasPrefix(base.Text, "You are an agent managed by Meowstro") {
		t.Fatalf("base layer %+v", base)
	}
	if r := byID["role"]; !strings.Contains(r.Text, "ROLE TEXT") || r.Delivery != "every turn" {
		t.Fatalf("role layer %+v", r)
	}
	if p := byID["project:"+proj.ID]; p.Text != "# Project context: ctx\nPROJECT RULES" {
		t.Fatalf("project layer %q", p.Text)
	}
	agents := byID["repo_file:AGENTS.md"]
	if !agents.Truncated || agents.Bytes != len(big) || len(agents.Text) > 64<<10 || !utf8.ValidString(agents.Text) || agents.Delivery != "provider-native" || agents.Kind != "repo_file" {
		t.Fatalf("AGENTS.md layer: truncated %v bytes %d text %d", agents.Truncated, agents.Bytes, len(agents.Text))
	}
	if mem := byID["provider_memory:MEMORY.md"]; mem.Text != "the index" || mem.Kind != "provider_memory" || mem.Truncated {
		t.Fatalf("memory layer %+v", mem)
	}
	if _, ok := byID["repo_file:CLAUDE.md"]; ok {
		t.Fatal("a symlink that leaves the worktree must not be read")
	}
	if strings.Contains(string(mustJSON(t, v)), "hunter2") {
		t.Fatal("secret file leaked into the context view")
	}

	var cv core.ContextView
	e.must("GET", "/agents/"+cop.ID+"/context", nil, &cv)
	if cv.Layers[0].Delivery != "first message" {
		t.Fatalf("copilot delivery %q", cv.Layers[0].Delivery)
	}
	for _, l := range cv.Layers {
		if l.Kind == "provider_memory" {
			t.Fatalf("copilot has no memory layers, got %+v", l)
		}
	}
	if code := e.do("GET", "/agents/nope/context", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown agent: got %d", code)
	}
}

func TestAgentContextRepoFilesPerProtocol(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	agy, err := e.m.NewAccount(ctx, store.Account{Provider: "agy", Label: "agy test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	cop, err := e.m.NewAccount(ctx, store.Account{Provider: "copilot", Label: "Copilot files test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "files"}, &proj)
	var ag, cp store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": agy.ID}, &ag)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": cop.ID}, &cp)
	write := func(root, rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home, _ := e.m.AccountHome(ctx, agy.ID)
	write(home, ".gemini/GEMINI.md", "GLOBAL")
	write(ag.WorktreePath, "AGENTS.md", "AGENTS")
	write(ag.WorktreePath, "GEMINI.md", "GEMINI")
	write(ag.WorktreePath, "CLAUDE.md", "CLAUDE")
	write(ag.WorktreePath, ".agents/rules/always.md", "---\ntrigger: always_on\n---\nRULE A")
	write(ag.WorktreePath, ".agents/rules/manual.md", "---\ntrigger: manual\n---\nRULE M")
	write(ag.WorktreePath, ".agents/mcp_config.json", "{}")
	write(cp.WorktreePath, "AGENTS.md", "AGENTS")
	write(cp.WorktreePath, "CLAUDE.md", "CLAUDE")
	write(cp.WorktreePath, ".github/copilot-instructions.md", "COPILOT")
	write(cp.WorktreePath, ".github/instructions/go.instructions.md", "GO")
	write(cp.WorktreePath, "GEMINI.md", "not for copilot")

	ids := func(id string) []string {
		var v core.ContextView
		e.must("GET", "/agents/"+id+"/context", nil, &v)
		var out []string
		for _, l := range v.Layers {
			if l.Kind == "repo_file" {
				out = append(out, l.ID)
				if l.Delivery != "provider-native" {
					t.Fatalf("%s delivery %q", l.ID, l.Delivery)
				}
			}
		}
		return out
	}
	if got, want := ids(ag.ID), "repo_file:global:GEMINI.md,repo_file:AGENTS.md,repo_file:GEMINI.md,repo_file:.agents/rules/always.md"; strings.Join(got, ",") != want {
		t.Fatalf("agy repo files %v, want %s", got, want)
	}
	if got, want := ids(cp.ID), "repo_file:AGENTS.md,repo_file:CLAUDE.md,repo_file:.github/copilot-instructions.md,repo_file:.github/instructions/go.instructions.md"; strings.Join(got, ",") != want {
		t.Fatalf("copilot repo files %v, want %s", got, want)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestGeneralContext(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "gc"}, &proj)
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"context": "PROJ RULES"}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "context": "ROLE TEXT"}, &pv)

	var g struct{ Text string }
	e.must("GET", "/settings/general-context", nil, &g)
	if g.Text != "" {
		t.Fatalf("unset: %q", g.Text)
	}
	layerIDs := func() []string {
		var v core.ContextView
		e.must("GET", "/agents/"+pv.ID+"/context", nil, &v)
		var ids []string
		for _, l := range v.Layers {
			ids = append(ids, l.ID)
		}
		return ids
	}
	want := func(ids ...string) string { return strings.Join(ids, ",") }
	if got := want(layerIDs()...); got != want("base", "purrvisor", "role", "project:"+proj.ID) {
		t.Fatalf("no general layer when unset: %s", got)
	}

	e.must("PUT", "/settings/general-context", map[string]string{"text": " \n\t"}, &g)
	if g.Text != "" || len(layerIDs()) != 4 {
		t.Fatalf("whitespace-only must clear: %q %v", g.Text, layerIDs())
	}

	big := strings.Repeat("x", 32<<10+1)
	if status := e.do("PUT", "/settings/general-context", map[string]string{"text": big}, nil); status != http.StatusBadRequest {
		t.Fatalf("oversize: status %d", status)
	}
	if status := e.do("PUT", "/settings/general-context", map[string]string{"text": strings.Repeat("x", 32<<10)}, nil); status != http.StatusOK {
		t.Fatalf("32KB: status %d", status)
	}
	e.must("PUT", "/settings/general-context", map[string]string{"text": "BE TERSE"}, &g)
	e.must("GET", "/settings/general-context", nil, &g)
	if g.Text != "BE TERSE" {
		t.Fatalf("get: %q", g.Text)
	}
	if got := want(layerIDs()...); got != want("base", "purrvisor", "general", "role", "project:"+proj.ID) {
		t.Fatalf("layer order %s", got)
	}
	var v core.ContextView
	e.must("GET", "/agents/"+pv.ID+"/context", nil, &v)
	if l := v.Layers[2]; l.Text != "# General instructions\nBE TERSE" || l.Kind != "node" || l.Source != "meowstro" {
		t.Fatalf("general layer %+v", l)
	}
	a, err := e.m.DB.GetAgent(ctx, pv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if composed := e.m.ComposeContext(ctx, a); !strings.Contains(composed, "BE TERSE") || strings.Index(composed, "BE TERSE") > strings.Index(composed, "ROLE TEXT") {
		t.Fatalf("composed context misses or misorders the general layer: %q", composed)
	}

	e.must("PUT", "/settings/general-context", map[string]string{"text": ""}, &g)
	if len(layerIDs()) != 4 {
		t.Fatalf("cleared layer still present: %v", layerIDs())
	}
}

func TestWhoamiSlim(t *testing.T) {
	t.Parallel()
	c := newCats(t, "Ann")
	pv := c.pv.ID
	unesc := func(s string) string { return strings.NewReplacer(`\"`, `"`, `\n`, "\n").Replace(s) }
	tr0 := len(c.transcript(pv))
	c.must("POST", "/agents/"+pv+"/messages", map[string]string{"text": "tool whoami {}"}, nil)
	eventually(t, "slim whoami", func() bool { return strings.Contains(c.transcript(pv), "can_add_projects") })
	slim := unesc(c.transcript(pv))[tr0:]
	t.Logf("slim whoami transcript bytes: %d", len(c.transcript(pv))-tr0)
	for _, want := range []string{`"limits"`, `"max_children":6`, `"permissions"`, `"context_tokens"`, `"capabilities"`, `"children"`} {
		if !strings.Contains(slim, want) {
			t.Fatalf("slim whoami lacks %s:\n%s", want, slim)
		}
	}
	for _, no := range []string{"avatar_seed", `"epoch"`, "created_at", `"max_depth":1,"max_children`, "account_label", `"context":"`, "worktree_path", "tokens_total"} {
		if strings.Contains(slim, no) {
			t.Fatalf("slim whoami should omit %s:\n%s", no, slim)
		}
	}
	tr1 := len(c.transcript(pv))
	c.must("POST", "/agents/"+pv+"/messages", map[string]string{"text": `tool whoami {"include":["all","context"]}`}, nil)
	eventually(t, "full whoami", func() bool { return strings.Contains(c.transcript(pv), "avatar_seed") })
	t.Logf("full whoami transcript bytes: %d", len(c.transcript(pv))-tr1)
}

// A Purrvisor works in a worktree of its primary project (the first of project_ids).
func TestPurrvisorPrimaryProject(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	data := e.m.Cfg.DataDir
	claude, err := e.m.NewAccount(ctx, store.Account{Provider: "claude", Label: "Claude pv"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var a, b store.Project
	e.must("POST", "/projects", map[string]any{"name": "alpha"}, &a)
	e.must("POST", "/projects", map[string]any{"name": "beta"}, &b)

	if code := e.do("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "NoHome", "account_id": claude.ID}, nil); code != 400 {
		t.Fatalf("a Purrvisor without project: %d", code)
	}
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Cleo", "project_ids": []string{a.ID, b.ID}, "account_id": claude.ID}, &pv)
	wtA := filepath.Join(data, "work", "alpha", "cleo")
	if pv.WorktreePath != wtA || !exists(wtA) || !strings.HasPrefix(pv.Branch, "purrvisor/cleo-") || pv.ProjectID != "" || len(pv.ProjectIDs) != 2 || pv.ProjectIDs[0] != a.ID {
		t.Fatalf("created: %+v", pv)
	}
	// startup context names the project, the worktree and the merge right
	var cv core.ContextView
	e.must("GET", "/agents/"+pv.ID+"/context", nil, &cv)
	var role string
	for _, l := range cv.Layers {
		if l.ID == "purrvisor" {
			role = l.Text
		}
	}
	for _, want := range []string{"Primary project: alpha (id " + a.ID, wtA, pv.Branch, "asks the user for approval"} {
		if !strings.Contains(role, want) {
			t.Fatalf("purrvisor layer lacks %q:\n%s", want, role)
		}
	}
	// commits in the worktree carry the attribution trailer once a turn has run
	home, _ := e.m.AccountHome(ctx, claude.ID)
	key := func(p string) string {
		return filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(p))
	}
	keyDir := func(cwd string) string { return key(cwd) } // sessions: by cwd
	memOf := func(wt string) string {                     // memory: by the git common dir of the worktree
		out, err := exec.Command("git", "-C", wt, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(key(strings.TrimSpace(string(out))), "memory")
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "hello"}, nil)
	eventually(t, "trailer on a commit in the worktree", func() bool {
		cmd := exec.Command("git", "-C", wtA, "commit", "--allow-empty", "-m", "chore: x")
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e.x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e.x")
		if err := cmd.Run(); err != nil {
			return false
		}
		out, _ := exec.Command("git", "-C", wtA, "log", "-1", "--format=%B").Output()
		return strings.Contains(string(out), "Co-Authored-By: Cleo (Meowstro)")
	})

	// reordering moves the cat on its next turn; memory and sessions follow it; the old worktree stays
	if err := os.MkdirAll(keyDir(wtA), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(keyDir(wtA), "session.jsonl"), []byte("cleo session"), 0o644)
	os.MkdirAll(memOf(wtA), 0o755)
	os.WriteFile(filepath.Join(memOf(wtA), "MEMORY.md"), []byte("alpha memory"), 0o644)
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"project_ids": []string{b.ID, a.ID}}, &pv)
	wtB := filepath.Join(data, "work", "beta", "cleo")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "again"}, nil)
	eventually(t, "moved to the beta worktree", func() bool { e.must("GET", "/agents/"+pv.ID, nil, &pv); return pv.WorktreePath == wtB })
	if !exists(wtA) || !exists(wtB) {
		t.Fatal("both worktrees must stay on disk")
	}
	eventually(t, "session moved with the cat", func() bool { // the worktree row appears just before the folder move
		got, err := os.ReadFile(filepath.Join(keyDir(wtB), "session.jsonl"))
		return err == nil && string(got) == "cleo session"
	})
	// memory belongs to the project's git root: alpha's stays with alpha and is not copied into beta
	if got, _ := os.ReadFile(filepath.Join(memOf(wtA), "MEMORY.md")); string(got) != "alpha memory" {
		t.Fatalf("alpha memory: %q", got)
	}
	if exists(filepath.Join(memOf(wtB), "MEMORY.md")) {
		t.Fatal("alpha's memory leaked into beta")
	}
	// moving back reuses the first worktree
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"project_ids": []string{a.ID, b.ID}}, &pv)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "back"}, nil)
	eventually(t, "back in the alpha worktree", func() bool { e.must("GET", "/agents/"+pv.ID, nil, &pv); return pv.WorktreePath == wtA })

	// a Purrvisor that predates this (no project, scratch folder) gets its worktree on the next turn, memory included
	var old store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Stub", "account_id": claude.ID, "settings": map[string]any{"cwd": "scratch"}}, &old)
	legacy, err := e.m.DB.CreateAgent(ctx, store.Agent{Name: "Gandalf", Kind: "purrvisor", NodeID: old.NodeID, AccountID: claude.ID,
		Settings: json.RawMessage(`{"scratch_dir":"_no-project/gandalf"}`)})
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(data, "scratch", "_no-project", "gandalf")
	os.MkdirAll(filepath.Join(keyDir(scratch), "memory"), 0o755) // scratch folder: memory keyed on itself
	os.WriteFile(filepath.Join(keyDir(scratch), "memory", "MEMORY.md"), []byte("old memory"), 0o644)
	e.must("POST", "/agents/"+legacy.ID+"/messages", map[string]string{"text": "still here"}, nil) // no project: nothing moves
	e.must("PATCH", "/agents/"+legacy.ID, map[string]any{"project_ids": []string{b.ID}}, nil)
	e.must("POST", "/agents/"+legacy.ID+"/messages", map[string]string{"text": "now with a project"}, nil)
	wtG := filepath.Join(data, "work", "beta", "gandalf")
	eventually(t, "legacy Purrvisor got its worktree", func() bool {
		var g store.Agent
		e.must("GET", "/agents/"+legacy.ID, nil, &g)
		return g.WorktreePath == wtG
	})
	eventually(t, "legacy memory moved", func() bool {
		got, err := os.ReadFile(filepath.Join(memOf(wtG), "MEMORY.md"))
		return err == nil && string(got) == "old memory"
	})
}
