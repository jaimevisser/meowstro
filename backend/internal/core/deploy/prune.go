package deploy

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// BackupKeepKey is the node-local setting (setting table) for how many pre-migration backups survive a clean
// start. Absent or invalid: DefaultBackupKeep; below 1: 1.
const (
	BackupKeepKey     = "deploy.backups_keep"
	DefaultBackupKeep = 3
)

// backupRe matches a backup main file: the deploy backups and the legacy meowstro.db.pre-names. Never the live DB.
var backupRe = regexp.MustCompile(`^meowstro\.db\.pre-[A-Za-z0-9._-]+$`)

// PruneResult is what PruneBackups removed.
type PruneResult struct {
	Backups int   // backup sets removed (main file, or an orphan companion)
	Files   int   // files removed, companions included
	Bytes   int64 // their total size
}

// BackupKeep reads the keep-N setting.
func BackupKeep(ctx context.Context, db *store.DB) int {
	v, err := db.GetSetting(ctx, BackupKeepKey)
	if err != nil {
		return DefaultBackupKeep
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return DefaultBackupKeep
	}
	return max(n, 1)
}

// PruneBackups keeps the newest keep backups in dir (by mtime, not name) and removes older ones with their
// -shm/-wal companions, plus companions whose backup is gone. Only files matching the backup pattern are touched.
// Call it only after a clean node start.
func PruneBackups(dir string, keep int) PruneResult {
	keep = max(keep, 1)
	ents, err := os.ReadDir(dir)
	if err != nil {
		slog.Warn("deploy: backup prune: cannot read the data dir", "err", err)
		return PruneResult{}
	}
	type set struct {
		base  string
		mtime int64
		files []string // full names incl. companions
	}
	sets := map[string]*set{}
	var orphans []string
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || !backupRe.MatchString(name) {
			continue
		}
		companion := false
		for _, suf := range []string{"-shm", "-wal"} {
			if strings.HasSuffix(name, suf) {
				companion = true
			}
		}
		if !companion {
			info, err := e.Info()
			if err != nil {
				continue
			}
			sets[name] = &set{base: name, mtime: info.ModTime().UnixNano(), files: []string{name}}
		}
	}
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || !backupRe.MatchString(name) {
			continue
		}
		for _, suf := range []string{"-shm", "-wal"} {
			if strings.HasSuffix(name, suf) {
				if s := sets[strings.TrimSuffix(name, suf)]; s != nil {
					s.files = append(s.files, name)
				} else {
					orphans = append(orphans, name)
				}
			}
		}
	}
	all := make([]*set, 0, len(sets))
	for _, s := range sets {
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].mtime != all[j].mtime {
			return all[i].mtime > all[j].mtime
		}
		return all[i].base > all[j].base
	})
	var res PruneResult
	rm := func(name string) {
		p := filepath.Join(dir, name)
		info, err := os.Lstat(p)
		if err != nil {
			return
		}
		if err := os.Remove(p); err != nil {
			slog.Warn("deploy: backup prune: remove failed", "file", name, "err", err)
			return
		}
		res.Files++
		res.Bytes += info.Size()
	}
	if len(all) > keep {
		for _, s := range all[keep:] {
			for _, f := range s.files {
				rm(f)
			}
			res.Backups++
		}
	}
	for _, f := range orphans {
		rm(f)
	}
	if res.Files > 0 {
		slog.Info("deploy: pruned old database backups", "backups", res.Backups, "files", res.Files, "bytes", res.Bytes, "kept", min(keep, len(all)))
	}
	return res
}

// PruneBackups applies the keep-N setting to the data dir (called once, after the node started cleanly).
func (s *Service) PruneBackups(ctx context.Context) PruneResult {
	if s.d.DataDir == "" {
		return PruneResult{}
	}
	return PruneBackups(s.d.DataDir, BackupKeep(ctx, s.d.DB))
}
