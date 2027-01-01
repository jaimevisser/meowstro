package deploy

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func write(t *testing.T, dir, name string, age time.Duration) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return err == nil
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	// names sort opposite to age: the mtime decides
	write(t, dir, "meowstro.db.pre-aaaa.bak", 1*time.Hour)
	write(t, dir, "meowstro.db.pre-bbbb.bak", 2*time.Hour)
	write(t, dir, "meowstro.db.pre-bbbb.bak-wal", 2*time.Hour)
	write(t, dir, "meowstro.db.pre-cccc.bak", 3*time.Hour)
	write(t, dir, "meowstro.db.pre-cccc-2.bak", 4*time.Hour)
	write(t, dir, "meowstro.db.pre-cccc-2.bak-shm", 4*time.Hour)
	write(t, dir, "meowstro.db.pre-dddd.bak", 5*time.Hour)
	write(t, dir, "meowstro.db.pre-names", 99*time.Hour)
	write(t, dir, "meowstro.db.pre-gone.bak-shm", 1*time.Hour) // orphan
	for _, live := range []string{"meowstro.db", "meowstro.db-wal", "meowstro.db-shm", "node.key", "notes.bak"} {
		write(t, dir, live, 500*time.Hour)
	}
	res := PruneBackups(dir, 3)
	for _, n := range []string{"meowstro.db.pre-aaaa.bak", "meowstro.db.pre-bbbb.bak", "meowstro.db.pre-bbbb.bak-wal", "meowstro.db.pre-cccc.bak"} {
		if !exists(dir, n) {
			t.Errorf("%s was removed", n)
		}
	}
	for _, n := range []string{"meowstro.db.pre-cccc-2.bak", "meowstro.db.pre-cccc-2.bak-shm", "meowstro.db.pre-dddd.bak", "meowstro.db.pre-names", "meowstro.db.pre-gone.bak-shm"} {
		if exists(dir, n) {
			t.Errorf("%s still exists", n)
		}
	}
	for _, n := range []string{"meowstro.db", "meowstro.db-wal", "meowstro.db-shm", "node.key", "notes.bak"} {
		if !exists(dir, n) {
			t.Errorf("live/unrelated file %s was touched", n)
		}
	}
	if res.Backups != 3 || res.Files != 5 || res.Bytes != 25 {
		t.Errorf("result %+v", res)
	}
}

func TestPruneBackupsKeepMinimumAndSetting(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "meowstro.db.pre-a.bak", 1*time.Hour)
	write(t, dir, "meowstro.db.pre-b.bak", 2*time.Hour)
	PruneBackups(dir, 0) // clamps to 1
	if !exists(dir, "meowstro.db.pre-a.bak") || exists(dir, "meowstro.db.pre-b.bak") {
		t.Error("keep 0 must keep exactly the newest")
	}
}

func TestPruneBackupsNothingToDo(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "meowstro.db.pre-a.bak", time.Hour)
	if res := PruneBackups(dir, 3); res.Files != 0 || !exists(dir, "meowstro.db.pre-a.bak") {
		t.Errorf("%+v", res)
	}
	if res := PruneBackups(filepath.Join(dir, "missing"), 3); res.Files != 0 {
		t.Errorf("%+v", res)
	}
}

func TestPlanBackupsProtectsAndReports(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "meowstro.db.pre-new.bak", 1*time.Hour)
	write(t, dir, "meowstro.db.pre-pend.bak", 5*time.Hour)
	write(t, dir, "meowstro.db.pre-old.bak", 9*time.Hour)
	write(t, dir, "meowstro.db.pre-old.bak-wal", 9*time.Hour)
	plan := PlanBackups(dir, 1, map[string]bool{filepath.Join(dir, "meowstro.db.pre-pend.bak"): true})
	got := map[string]string{}
	for _, f := range plan {
		r := f.Reason
		if f.Remove {
			r += "/rm"
		}
		got[filepath.Base(f.Path)] = r
	}
	want := map[string]string{
		"meowstro.db.pre-new.bak": "newest", "meowstro.db.pre-pend.bak": "deploy_pending",
		"meowstro.db.pre-old.bak": "older/rm", "meowstro.db.pre-old.bak-wal": "companion/rm",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("plan %v", got)
	}
	// planning deletes nothing
	if !exists(dir, "meowstro.db.pre-old.bak") {
		t.Fatal("PlanBackups removed a file")
	}
	if res := ApplyBackupPlan(plan); res.Backups != 1 || res.Files != 2 || !exists(dir, "meowstro.db.pre-pend.bak") {
		t.Errorf("%+v", res)
	}
}

// The service plans both backup folders and protects the backup of a deploy still being verified.
func TestServicePrunesBothFoldersKeepsPendingDeploy(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	bdir := filepath.Join(h.dir, "backups")
	if err := os.Mkdir(bdir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.db.SetSetting(ctx, BackupKeepKey, "1")
	write(t, h.dir, "meowstro.db.pre-a.bak", 1*time.Hour)
	write(t, h.dir, "meowstro.db.pre-b.bak", 2*time.Hour) // the installing deploy's
	write(t, h.dir, "meowstro.db.pre-c.bak", 3*time.Hour)
	write(t, bdir, "meowstro.db.pre-x-1.bak", 1*time.Hour)
	write(t, bdir, "meowstro.db.pre-x-2.bak", 2*time.Hour)
	d, err := h.db.CreateDeploy(ctx, store.Deploy{State: store.DeployInstalling})
	if err != nil {
		t.Fatal(err)
	}
	d.BackupPath = filepath.Join(h.dir, "meowstro.db.pre-b.bak")
	if err := h.db.UpdateDeploy(ctx, d); err != nil {
		t.Fatal(err)
	}
	res := h.s.PruneBackups(ctx)
	if res.Backups != 2 {
		t.Errorf("%+v", res)
	}
	for _, n := range []string{"meowstro.db.pre-a.bak", "meowstro.db.pre-b.bak"} {
		if !exists(h.dir, n) {
			t.Errorf("%s removed", n)
		}
	}
	if exists(h.dir, "meowstro.db.pre-c.bak") || exists(bdir, "meowstro.db.pre-x-2.bak") || !exists(bdir, "meowstro.db.pre-x-1.bak") {
		t.Error("wrong files pruned")
	}
	if !exists(h.dir, "meowstro.db") {
		t.Error("live db touched")
	}
}
