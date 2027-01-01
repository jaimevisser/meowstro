package deploy

import (
	"context"
	"errors"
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

// Why a backup file stays or goes (BackupFile.Reason).
const (
	BackupNewest    = "newest"         // one of the newest keep sets in its folder: kept
	BackupPending   = "deploy_pending" // the backup of a deploy not yet verified, or of the latest (failed) deploy: kept
	BackupOlder     = "older"          // older than the newest keep: removed
	BackupOrphan    = "orphan"         // a -shm/-wal whose backup is gone: removed
	BackupCompanion = "companion"      // a -shm/-wal that follows its backup (Remove says which way)
)

// BackupFile is one backup file and what a prune does with it.
type BackupFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Mtime  int64  `json:"mtime"` // unix ms
	Remove bool   `json:"remove"`
	Reason string `json:"reason"` // newest | deploy_pending | older | orphan | companion
}

// PruneResult is what PruneBackups removed.
type PruneResult struct {
	Backups int   `json:"backups"` // backup sets removed (orphan companions count as files only)
	Files   int   `json:"files"`   // files removed, companions included
	Bytes   int64 `json:"bytes"`   // their total size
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

// PlanBackups decides every backup file in dir: the newest keep sets (by mtime, not name) stay, older ones go with
// their -shm/-wal companions, companions whose backup is gone go. A set whose main file path is in protect stays
// (and does not count against keep). Only files matching the backup pattern are listed. Newest first.
func PlanBackups(dir string, keep int, protect map[string]bool) []BackupFile {
	keep = max(keep, 1)
	ents, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("deploy: backup prune: cannot read the folder", "dir", dir, "err", err)
		}
		return nil
	}
	type set struct {
		main  BackupFile
		comps []BackupFile
	}
	file := func(e os.DirEntry) (BackupFile, bool) {
		info, err := e.Info()
		if err != nil {
			return BackupFile{}, false
		}
		return BackupFile{Path: filepath.Join(dir, e.Name()), Bytes: info.Size(), Mtime: info.ModTime().UnixMilli()}, true
	}
	companionOf := func(name string) string {
		for _, suf := range []string{"-shm", "-wal"} {
			if strings.HasSuffix(name, suf) {
				return strings.TrimSuffix(name, suf)
			}
		}
		return ""
	}
	sets := map[string]*set{}
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || !backupRe.MatchString(name) || companionOf(name) != "" {
			continue
		}
		if f, ok := file(e); ok {
			sets[name] = &set{main: f}
		}
	}
	var orphans []BackupFile
	for _, e := range ents {
		name := e.Name()
		base := companionOf(name)
		if !e.Type().IsRegular() || !backupRe.MatchString(name) || base == "" {
			continue
		}
		f, ok := file(e)
		if !ok {
			continue
		}
		if s := sets[base]; s != nil {
			s.comps = append(s.comps, f)
		} else {
			f.Remove, f.Reason = true, BackupOrphan
			orphans = append(orphans, f)
		}
	}
	all := make([]*set, 0, len(sets))
	for _, s := range sets {
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].main.Mtime != all[j].main.Mtime {
			return all[i].main.Mtime > all[j].main.Mtime
		}
		return all[i].main.Path > all[j].main.Path
	})
	var out []BackupFile
	kept := 0
	for _, s := range all {
		switch {
		case protect[filepath.Clean(s.main.Path)]:
			s.main.Reason = BackupPending
		case kept < keep:
			s.main.Reason = BackupNewest
			kept++
		default:
			s.main.Remove, s.main.Reason = true, BackupOlder
		}
		out = append(out, s.main)
		sort.Slice(s.comps, func(i, j int) bool { return s.comps[i].Path < s.comps[j].Path })
		for _, c := range s.comps {
			c.Remove, c.Reason = s.main.Remove, BackupCompanion
			out = append(out, c)
		}
	}
	return append(out, orphans...)
}

// ApplyBackupPlan removes the files the plan marks Remove (re-checking each name against the backup pattern).
func ApplyBackupPlan(plan []BackupFile) PruneResult {
	var res PruneResult
	for _, f := range plan {
		if !f.Remove || !backupRe.MatchString(filepath.Base(f.Path)) {
			continue
		}
		info, err := os.Lstat(f.Path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(f.Path); err != nil {
			slog.Warn("deploy: backup prune: remove failed", "file", f.Path, "err", err)
			continue
		}
		res.Files++
		res.Bytes += info.Size()
		if f.Reason == BackupOlder {
			res.Backups++
		}
	}
	if res.Files > 0 {
		slog.Info("deploy: pruned old database backups", "backups", res.Backups, "files", res.Files, "bytes", res.Bytes)
	}
	return res
}

// PruneBackups keeps the newest keep backups in dir and removes the rest (PlanBackups, nothing protected).
func PruneBackups(dir string, keep int) PruneResult {
	return ApplyBackupPlan(PlanBackups(dir, keep, nil))
}

// BackupDirs are the folders that hold backups: the data dir (the restart coordinator and the legacy .pre-names)
// and <data>/backups (scripts/install-linux.sh).
func BackupDirs(dataDir string) []string {
	if dataDir == "" {
		return nil
	}
	return []string{dataDir, filepath.Join(dataDir, "backups")}
}

// BackupPlan is the prune plan for every backup folder, protecting the backup of a deploy that is still being
// verified and of the latest deploy when it failed (the rollback copy).
func (s *Service) BackupPlan(ctx context.Context) []BackupFile {
	protect := map[string]bool{}
	if open, err := s.d.DB.DeploysIn(ctx, store.DeployInstalling); err == nil {
		for _, d := range open {
			if d.BackupPath != "" {
				protect[filepath.Clean(d.BackupPath)] = true
			}
		}
	}
	if d, err := s.d.DB.LatestDeploy(ctx); err == nil && d.State == store.DeployFailed && d.BackupPath != "" {
		protect[filepath.Clean(d.BackupPath)] = true
	}
	keep := BackupKeep(ctx, s.d.DB)
	out := []BackupFile{}
	for _, dir := range BackupDirs(s.d.DataDir) {
		out = append(out, PlanBackups(dir, keep, protect)...)
	}
	return out
}

// PruneBackups applies the keep-N setting to the backup folders. Call it only once the node started cleanly
// (the end of core.New, or a user's clean-up on a running node).
func (s *Service) PruneBackups(ctx context.Context) PruneResult {
	return ApplyBackupPlan(s.BackupPlan(ctx))
}
