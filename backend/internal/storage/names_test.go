package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// An old id-named data dir: project "My App" (repo + two cats named Kit with worktrees), a purrvisor with a scratch dir,
// and Claude session folders keyed on the old cwds.
func TestMigrateNames(t *testing.T) {
	data := t.TempDir()
	db, err := store.Open(filepath.Join(data, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := filepath.Join(data, "repos", "P1.git")
	wt1 := filepath.Join(data, "work", "P1", "A1")
	wt2 := filepath.Join(data, "work", "P1", "A2")
	scratch := filepath.Join(data, "scratch", "A3")
	home := filepath.Join(data, "accounts", "ACC", "home")
	os.MkdirAll(filepath.Join(data, "work", "P1"), 0o755)
	os.MkdirAll(filepath.Dir(repo), 0o755)
	os.MkdirAll(scratch, 0o755)
	os.WriteFile(filepath.Join(scratch, "drop.txt"), []byte("hi"), 0o644)
	git(t, data, "init", "--bare", "-b", "main", repo)
	seed := filepath.Join(t.TempDir(), "seed")
	git(t, data, "init", "-b", "main", seed)
	os.WriteFile(filepath.Join(seed, "f.txt"), []byte("x"), 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-m", "init")
	git(t, seed, "push", repo, "main")
	git(t, repo, "worktree", "add", "-b", "agent/a", wt1, "main")
	git(t, repo, "worktree", "add", "-b", "agent/b", wt2, "main")
	sess := func(p string) string { return filepath.Join(home, ".claude", "projects", encodeClaude(p)) }
	for _, p := range []string{wt1, scratch} {
		os.MkdirAll(sess(p), 0o755)
		os.WriteFile(filepath.Join(sess(p), "s.jsonl"), []byte("history"), 0o644)
	}
	db.Exec(`PRAGMA foreign_keys=OFF`)
	for _, q := range []string{
		`INSERT INTO setting(key,value) VALUES('node_id','n1')`,
		`INSERT INTO project(id,name,created_at) VALUES('P1','My App',1)`,
		`INSERT INTO account_node(account_id,node_id,home_path) VALUES('ACC','n1','` + home + `')`,
		`INSERT INTO project_replica(project_id,node_id,repo_path,is_origin) VALUES('P1','n1','` + repo + `',1)`,
		`INSERT INTO agent(id,name,kind,avatar_seed,project_id,node_id,account_id,created_at) VALUES('A1','Kit','agent','s','P1','n1','ACC',1)`,
		`INSERT INTO agent(id,name,kind,avatar_seed,project_id,node_id,account_id,created_at) VALUES('A2','Kit','agent','s','P1','n1','ACC',2)`,
		`INSERT INTO agent(id,name,kind,avatar_seed,node_id,account_id,created_at) VALUES('A3','Whiskers','purrvisor','s','n1','ACC',3)`,
		`INSERT INTO worktree(id,project_id,agent_id,node_id,path,branch,base_ref,state,created_at) VALUES('w1','P1','A1','n1','` + wt1 + `','agent/a','b','active',1)`,
		`INSERT INTO worktree(id,project_id,agent_id,node_id,path,branch,base_ref,state,created_at) VALUES('w2','P1','A2','n1','` + wt2 + `','agent/b','b','abandoned',2)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	// a name is already taken: the migration must pick the next free one and never overwrite
	os.MkdirAll(filepath.Join(data, "repos", "My-App.git"), 0o755)
	os.WriteFile(filepath.Join(data, "repos", "My-App.git", "keep"), []byte("x"), 0o644)

	rep, err := MigrateNames(data, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Repos != 1 || rep.Worktrees != 2 || rep.Scratch != 1 {
		t.Fatalf("report %+v", rep)
	}
	nrepo := filepath.Join(data, "repos", "My-App-2.git")
	nwt1, nwt2 := filepath.Join(data, "work", "My-App-2", "Kit"), filepath.Join(data, "work", "My-App-2", "Kit-2")
	nscratch := filepath.Join(data, "scratch", "_no-project", "Whiskers")
	for _, p := range []string{nrepo, nwt1, nwt2, filepath.Join(nscratch, "drop.txt"), filepath.Join(data, "repos", "My-App.git", "keep"), filepath.Join(data, "meowstro.db.pre-names")} {
		if !exists(p) {
			t.Errorf("missing %s", p)
		}
	}
	for _, p := range []string{repo, wt1, wt2, scratch, filepath.Join(data, "work", "P1")} {
		if exists(p) {
			t.Errorf("old folder still there: %s", p)
		}
	}
	// stored paths follow, git still works in both directions
	var p1, p2, r, set string
	db.QueryRow(`SELECT path FROM worktree WHERE id='w1'`).Scan(&p1)
	db.QueryRow(`SELECT path FROM worktree WHERE id='w2'`).Scan(&p2)
	db.QueryRow(`SELECT repo_path FROM project_replica`).Scan(&r)
	db.QueryRow(`SELECT settings FROM agent WHERE id='A3'`).Scan(&set)
	if p1 != nwt1 || p2 != nwt2 || r != nrepo || !strings.Contains(set, `"scratch_dir":"_no-project/Whiskers"`) {
		t.Fatalf("db: %q %q %q %q", p1, p2, r, set)
	}
	for _, w := range []string{nwt1, nwt2} {
		git(t, w, "status", "--short")
		git(t, w, "log", "-1")
	}
	git(t, nrepo, "worktree", "list")
	if out := git(t, nrepo, "worktree", "list", "--porcelain"); !strings.Contains(out, nwt1) || strings.Contains(out, "/A1") {
		t.Fatalf("repo still links the old worktree path:\n%s", out)
	}
	// Claude's session folders followed the cwd move
	for _, p := range []string{nwt1, nscratch} {
		if b, err := os.ReadFile(filepath.Join(sess(p), "s.jsonl")); err != nil || string(b) != "history" {
			t.Errorf("claude session for %s: %v", p, err)
		}
	}
	for _, p := range []string{wt1, scratch} {
		if exists(sess(p)) {
			t.Errorf("old claude session folder stays: %s", sess(p))
		}
	}

	// second run: no-op
	if rep, err := MigrateNames(data, db.DB); err != nil || rep.Repos+rep.Worktrees+rep.Scratch != 0 {
		t.Fatalf("not idempotent: %+v %v", rep, err)
	}
}

func TestMigrateNamesFreshNode(t *testing.T) {
	data := t.TempDir()
	db, err := store.Open(filepath.Join(data, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if rep, err := MigrateNames(data, db.DB); err != nil || rep != (NamesReport{}) {
		t.Fatalf("%+v %v", rep, err)
	}
	if exists(filepath.Join(data, "meowstro.db.pre-names")) {
		t.Fatal("no backup when nothing moves")
	}
}
