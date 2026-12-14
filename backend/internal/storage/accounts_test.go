package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// makeOldAccounts builds an accounts dir with a credential-like file (0600), a private dir (0700), a symlink and an
// old mtime. The contents are dummy text; nothing here touches the real accounts dir.
func makeOldAccounts(t *testing.T, root string) string {
	old := filepath.Join(root, "state", "accounts")
	home := filepath.Join(old, "acc1", "home", ".claude")
	if err := os.MkdirAll(filepath.Join(home, "projects", "x", "memory"), 0o700); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(home, ".credentials.json")
	os.WriteFile(cred, []byte(`{"dummy":"not a real credential"}`), 0o600)
	os.WriteFile(filepath.Join(home, "projects", "x", "memory", "MEMORY.md"), []byte("# memory\n"), 0o644)
	os.WriteFile(filepath.Join(home, "ro.txt"), []byte("read only"), 0o400)
	os.Symlink("projects/x", filepath.Join(home, "link"))
	os.Chmod(filepath.Join(home, "projects"), 0o700)
	when := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	os.Chtimes(cred, when, when)
	return old
}

func TestMigrateAccountsCopiesAndVerifies(t *testing.T) {
	root := t.TempDir()
	old := makeOldAccounts(t, root)
	newDir := filepath.Join(root, "data", "accounts")
	done, err := MigrateAccounts(old, newDir)
	if err != nil || !done {
		t.Fatalf("migrate: %v %v", done, err)
	}
	cred := filepath.Join(newDir, "acc1", "home", ".claude", ".credentials.json")
	fi, err := os.Stat(cred)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("credential file: %v %v", fi, err)
	}
	oi, _ := os.Stat(filepath.Join(old, "acc1", "home", ".claude", ".credentials.json"))
	if !fi.ModTime().Equal(oi.ModTime()) {
		t.Fatalf("mtime not kept: %v vs %v", fi.ModTime(), oi.ModTime())
	}
	if d, _ := os.Stat(filepath.Join(newDir, "acc1", "home", ".claude", "projects")); d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", d.Mode().Perm())
	}
	if ro, _ := os.Stat(filepath.Join(newDir, "acc1", "home", ".claude", "ro.txt")); ro.Mode().Perm() != 0o400 {
		t.Fatalf("read-only mode %v", ro.Mode().Perm())
	}
	if tgt, err := os.Readlink(filepath.Join(newDir, "acc1", "home", ".claude", "link")); err != nil || tgt != "projects/x" {
		t.Fatalf("symlink: %q %v", tgt, err)
	}
	if _, err := os.Stat(filepath.Join(newDir, AccountsMarker)); err != nil {
		t.Fatal("marker missing")
	}
	if _, err := os.Stat(newDir + ".migrating"); !os.IsNotExist(err) {
		t.Fatal("temporary copy left behind")
	}
	// the old folder is untouched
	if _, err := os.Stat(cred[:0] + filepath.Join(old, "acc1", "home", ".claude", ".credentials.json")); err != nil {
		t.Fatal("the old folder must stay")
	}
	// idempotent: a second run does nothing, even when the old dir changed
	os.WriteFile(filepath.Join(old, "late.txt"), []byte("x"), 0o644)
	if done, err := MigrateAccounts(old, newDir); err != nil || done {
		t.Fatalf("second run: %v %v", done, err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "late.txt")); err == nil {
		t.Fatal("an existing new dir must not be touched")
	}
}

func TestMigrateAccountsNothingToDo(t *testing.T) {
	root := t.TempDir()
	if done, err := MigrateAccounts(filepath.Join(root, "missing"), filepath.Join(root, "new")); done || err != nil {
		t.Fatalf("no old dir: %v %v", done, err)
	}
	if done, err := MigrateAccounts(filepath.Join(root, "same"), filepath.Join(root, "same")); done || err != nil {
		t.Fatalf("same dir: %v %v", done, err)
	}
	if _, err := os.Stat(filepath.Join(root, "new")); err == nil {
		t.Fatal("nothing may be created")
	}
}

func TestMigrateAccountsPartialFailureLeavesNoHalfState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	root := t.TempDir()
	old := makeOldAccounts(t, root)
	bad := filepath.Join(old, "acc1", "home", ".claude", "unreadable")
	os.WriteFile(bad, []byte("x"), 0o000)
	defer os.Chmod(bad, 0o600)
	newDir := filepath.Join(root, "data", "accounts")
	if done, err := MigrateAccounts(old, newDir); err == nil || done {
		t.Fatalf("a failing copy must error: %v %v", done, err)
	}
	if _, err := os.Stat(newDir); !os.IsNotExist(err) {
		t.Fatal("no new accounts dir may exist after a failed copy")
	}
	if _, err := os.Stat(newDir + ".migrating"); !os.IsNotExist(err) {
		t.Fatal("the partial copy must be removed")
	}
	// after the cause is fixed the next start migrates normally
	os.Chmod(bad, 0o600)
	if done, err := MigrateAccounts(old, newDir); err != nil || !done {
		t.Fatalf("retry: %v %v", done, err)
	}
}

func TestMigrateAccountsCleansCrashLeftover(t *testing.T) {
	root := t.TempDir()
	old := makeOldAccounts(t, root)
	newDir := filepath.Join(root, "data", "accounts")
	os.MkdirAll(filepath.Join(newDir+".migrating", "junk"), 0o700) // a crashed earlier attempt
	if done, err := MigrateAccounts(old, newDir); err != nil || !done {
		t.Fatalf("migrate: %v %v", done, err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "junk")); err == nil {
		t.Fatal("leftover of a crashed attempt must not end up in the result")
	}
}

func TestResolveMigratesAndFixesHomes(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	data := filepath.Join(root, "data")
	old := makeOldAccounts(t, root)
	os.MkdirAll(data, 0o755)
	writePointer(state, Pointer{DataDir: data})
	// the database lives in the data dir and records the old home path
	db, err := store.Open(filepath.Join(data, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldHome := filepath.Join(old, "acc1", "home")
	db.Exec(`INSERT INTO node(id,name,url,is_self,created_at) VALUES('n1','n','',1,0)`)
	db.Exec(`INSERT INTO provider_account(id,provider,protocol,label,command,credential_kind,created_at) VALUES('acc1','claude','claude-headless','x','claude','login',0)`)
	db.Exec(`INSERT INTO account_node(account_id,node_id,home_path,status) VALUES('acc1','n1',?,'ready')`, oldHome)

	l := Resolve(state, "")
	if l.Accounts != filepath.Join(data, "accounts") || l.OldAccounts != old {
		t.Fatalf("layout: %+v", l)
	}
	if _, err := os.Stat(filepath.Join(l.Accounts, "acc1", "home", ".claude", ".credentials.json")); err != nil {
		t.Fatal("homes not copied")
	}
	n, err := FixAccountHomes(db.DB, l.OldAccounts, l.Accounts)
	if err != nil || n != 1 {
		t.Fatalf("fix homes: %d %v", n, err)
	}
	var home string
	db.QueryRow(`SELECT home_path FROM account_node WHERE account_id='acc1'`).Scan(&home)
	if home != filepath.Join(l.Accounts, "acc1", "home") {
		t.Fatalf("home path %q", home)
	}
	if n, _ := FixAccountHomes(db.DB, l.OldAccounts, l.Accounts); n != 0 {
		t.Fatalf("second fix changed %d rows", n)
	}
	// without a completed migration nothing is re-pointed
	if n, _ := FixAccountHomes(db.DB, l.OldAccounts, filepath.Join(root, "elsewhere")); n != 0 {
		t.Fatal("homes must only move to a migrated dir")
	}

	// data dir equal to the state dir: nothing to migrate, accounts stay put
	l2 := Resolve(filepath.Join(root, "state2"), "")
	if l2.Accounts != l2.OldAccounts {
		t.Fatalf("same dir layout: %+v", l2)
	}
}

func TestResolveFallsBackWhenMigrationFails(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	old := makeOldAccounts(t, root)
	// the data dir is a file, so <data>/accounts cannot be created
	data := filepath.Join(root, "data")
	os.WriteFile(data, []byte("x"), 0o644)
	writePointer(state, Pointer{DataDir: data})
	l := Resolve(state, "")
	if l.Accounts != old || l.LastError == "" {
		t.Fatalf("must stay on the old accounts dir and report: %+v", l)
	}
}

func TestMarkLoginsLoggedOutOnceAfterMigration(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	data := filepath.Join(root, "data")
	old := makeOldAccounts(t, root) // acc1 has a credentials file
	os.MkdirAll(filepath.Join(old, "acc2", "home", ".claude"), 0o700)
	os.MkdirAll(filepath.Join(old, "acc3", "home"), 0o700)
	os.MkdirAll(data, 0o755)
	writePointer(state, Pointer{DataDir: data})
	db, err := store.Open(filepath.Join(data, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`INSERT INTO node(id,name,url,is_self,created_at) VALUES('n1','n','',1,0)`)
	add := func(id, kind, protocol string) {
		db.Exec(`INSERT INTO provider_account(id,provider,protocol,label,command,credential_kind,created_at) VALUES(?,?,?,?,'c',?,0)`, id, "claude", protocol, "label-"+id, kind)
		db.Exec(`INSERT INTO account_node(account_id,node_id,home_path,status) VALUES(?,'n1',?,'ready')`, id, filepath.Join(old, id, "home"))
	}
	add("acc1", "login", "claude-headless") // credential file present: confirmed
	add("acc2", "login", "claude-headless") // keychain only: cannot be confirmed
	add("acc3", "token", "claude-headless") // token: unaffected
	l := Resolve(state, "")
	if _, err := FixAccountHomes(db.DB, l.OldAccounts, l.Accounts); err != nil {
		t.Fatal(err)
	}
	labels, err := MarkLoginsLoggedOut(db.DB, l.Accounts)
	if err != nil || len(labels) != 1 || labels[0] != "label-acc2" {
		t.Fatalf("marked: %v %v", labels, err)
	}
	status := func(id string) string {
		var s string
		db.QueryRow(`SELECT status FROM account_node WHERE account_id=?`, id).Scan(&s)
		return s
	}
	if status("acc1") != "ready" || status("acc2") != "logged_out" || status("acc3") != "ready" {
		t.Fatalf("statuses: %s %s %s", status("acc1"), status("acc2"), status("acc3"))
	}
	// once: after the user logs in again the next start must not mark it again
	db.Exec(`UPDATE account_node SET status='ready' WHERE account_id='acc2'`)
	if labels, _ := MarkLoginsLoggedOut(db.DB, l.Accounts); len(labels) != 0 || status("acc2") != "ready" {
		t.Fatalf("second run: %v %s", labels, status("acc2"))
	}
	// no migration, no marking
	if labels, _ := MarkLoginsLoggedOut(db.DB, filepath.Join(root, "never")); len(labels) != 0 {
		t.Fatal("marked without a migration")
	}
}
