package storage

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestMoveRepairsWorktreesAndPaths(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	from, to := state, filepath.Join(root, "new", "meowstro")

	os.MkdirAll(from, 0o755)
	// database with a project replica, a worktree and an account home
	db, err := store.Open(filepath.Join(from, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(from, "repos", "p1.git")
	wt := filepath.Join(from, "work", "p1", "a1")
	os.MkdirAll(filepath.Dir(repo), 0o755)
	os.MkdirAll(filepath.Dir(wt), 0o755)
	git(t, from, "init", "--bare", "-b", "main", repo)
	seed := filepath.Join(root, "seed")
	git(t, root, "init", "-b", "main", seed)
	os.WriteFile(filepath.Join(seed, "f.txt"), []byte("x"), 0o644)
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-m", "init")
	git(t, seed, "push", repo, "main")
	git(t, repo, "worktree", "add", "-b", "agent/x", wt, "main")

	db.Exec(`PRAGMA foreign_keys=OFF`)
	for _, q := range []string{
		`INSERT INTO node(id,name,is_self,created_at) VALUES('n1','n',1,1)`,
		`INSERT INTO project(id,name,created_at) VALUES('p1','p',1)`,
		`INSERT INTO project_replica(project_id,node_id,repo_path,is_origin) VALUES('p1','n1','` + repo + `',1)`,
		`INSERT INTO agent(id,name,kind,avatar_seed,node_id,account_id,status,settings,created_at) VALUES('a1','a','agent','a','n1','acc','idle','{}',1)`,
		`INSERT INTO worktree(id,project_id,agent_id,node_id,path,branch,base_ref,state,created_at) VALUES('w1','p1','a1','n1','` + wt + `','agent/x','b','active',1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	db.Close()

	if err := Move(from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(from, "repos")); !os.IsNotExist(err) {
		t.Fatal("old repos dir still present")
	}
	newWT := filepath.Join(to, "work", "p1", "a1")
	// the worktree must be fully functional at the new location
	if out := git(t, newWT, "status", "--short"); out != "" {
		t.Fatalf("status: %q", out)
	}
	git(t, newWT, "log", "-1")
	db2, err := store.Open(filepath.Join(to, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var p string
	if err := db2.QueryRow(`SELECT path FROM worktree WHERE id='w1'`).Scan(&p); err != nil || p != newWT {
		t.Fatalf("worktree path %q err %v", p, err)
	}
}

func TestValidate(t *testing.T) {
	cur := t.TempDir()
	if _, err := Validate(cur, "relative/path"); err == nil {
		t.Fatal("relative accepted")
	}
	if _, err := Validate(cur, filepath.Join(cur, "inside")); err == nil {
		t.Fatal("inside accepted")
	}
	ok := filepath.Join(t.TempDir(), "new")
	if got, err := Validate(cur, ok); err != nil || got != ok {
		t.Fatal(got, err)
	}
	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "x"), nil, 0o644)
	if _, err := Validate(cur, full); err == nil {
		t.Fatal("non-empty accepted")
	}
}
