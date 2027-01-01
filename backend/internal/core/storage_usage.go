package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
)

// Storage usage and clean-up (Settings → Storage): how much each part of the data dir takes, and what a clean-up
// would remove. A clean-up is the same two passes the node runs on its own: the backup prune (deploy.PlanBackups,
// also run at every clean start) and the worktree sweep (worktree_sweep.go, hourly). Both keep their own safety
// rules; the preview and the clean-up share the same decisions.

// Storage categories (StorageCategory.Key).
const (
	StorageDB        = "db"        // meowstro.db with its -wal/-shm
	StorageBackups   = "backups"   // meowstro.db.pre-* in the data dir and <data>/backups
	StorageRepos     = "repos"     // <data>/repos: the project replicas (bare clones)
	StorageWorktrees = "worktrees" // <data>/work: cat worktrees
	StorageScratch   = "scratch"   // <data>/scratch: scratch cats, the install checkout
	StorageAccounts  = "accounts"  // provider account homes
)

// StorageCategory is one part of the node's storage.
type StorageCategory struct {
	Key   string `json:"key"`  // db | backups | repos | worktrees | scratch | accounts
	Path  string `json:"path"` // the folder (or the DB file) it measures
	Bytes int64  `json:"bytes"`
}

// StorageSettings are the node-local clean-up settings.
type StorageSettings struct {
	BackupsKeep        int `json:"backups_keep"`         // backups kept per folder (minimum 1)
	WorktreeGraceHours int `json:"worktree_grace_hours"` // idle hours before a retired cat's worktree goes; 0 = never
}

// StoragePlan is the dry run of a clean-up.
type StoragePlan struct {
	Backups     []deploy.BackupFile `json:"backups"`      // every backup file, remove true = a clean-up deletes it
	Worktrees   WorktreeReport      `json:"worktrees"`    // reason eligible (with grace_hours > 0) = a clean-up removes it
	RemoveBytes int64               `json:"remove_bytes"` // what a clean-up would free
}

// StorageUsage is GET /storage/usage.
type StorageUsage struct {
	CheckedAt  int64             `json:"checked_at"`
	DataDir    string            `json:"data_dir"`
	Categories []StorageCategory `json:"categories"`
	TotalBytes int64             `json:"total_bytes"` // the sum of the categories
	Settings   StorageSettings   `json:"settings"`
	Plan       StoragePlan       `json:"plan"`
}

// StorageCleanup is what POST /storage/cleanup removed.
type StorageCleanup struct {
	At         int64              `json:"at"`
	Backups    deploy.PruneResult `json:"backups"`
	Worktrees  WorktreeSweep      `json:"worktrees"`
	BytesFreed int64              `json:"bytes_freed"`
}

// StorageSettings reads the clean-up settings.
func (m *Manager) StorageSettings(ctx context.Context) StorageSettings {
	return StorageSettings{BackupsKeep: deploy.BackupKeep(ctx, m.DB), WorktreeGraceHours: m.worktreeGrace(ctx)}
}

// SetStorageSettings validates and writes the clean-up settings.
func (m *Manager) SetStorageSettings(ctx context.Context, s StorageSettings) (StorageSettings, error) {
	if s.BackupsKeep < 1 || s.BackupsKeep > 100 {
		return StorageSettings{}, fmt.Errorf("%w: backups_keep must be 1..100", ErrBadRequest)
	}
	if s.WorktreeGraceHours < 0 || s.WorktreeGraceHours > 24*365 {
		return StorageSettings{}, fmt.Errorf("%w: worktree_grace_hours must be 0..8760", ErrBadRequest)
	}
	if err := m.DB.SetSetting(ctx, deploy.BackupKeepKey, strconv.Itoa(s.BackupsKeep)); err != nil {
		return StorageSettings{}, err
	}
	if err := m.DB.SetSetting(ctx, WorktreeGraceKey, strconv.Itoa(s.WorktreeGraceHours)); err != nil {
		return StorageSettings{}, err
	}
	return m.StorageSettings(ctx), nil
}

// StorageUsage measures the storage and plans a clean-up. Nothing is deleted. Sizes are walked on every call.
func (m *Manager) StorageUsage(ctx context.Context) StorageUsage {
	data := m.Cfg.DataDir
	u := StorageUsage{CheckedAt: m.clk.Now().UnixMilli(), DataDir: data, Settings: m.StorageSettings(ctx)}
	plan := StoragePlan{Backups: m.Deploy.BackupPlan(ctx), Worktrees: m.WorktreeReport(ctx)}
	var backupBytes int64
	for _, f := range plan.Backups {
		backupBytes += f.Bytes
		if f.Remove {
			plan.RemoveBytes += f.Bytes
		}
	}
	if plan.Worktrees.GraceHours > 0 {
		for _, w := range plan.Worktrees.Worktrees {
			if w.Reason == WorktreeEligible {
				plan.RemoveBytes += w.Bytes
			}
		}
	}
	u.Plan = plan
	db := filepath.Join(data, "meowstro.db")
	var file string // the file actually open (tests use another name)
	if err := m.DB.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&file); err == nil && file != "" {
		db = file
	}
	var dbBytes int64
	for _, suf := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(db + suf); err == nil {
			dbBytes += fi.Size()
		}
	}
	u.Categories = []StorageCategory{
		{Key: StorageDB, Path: db, Bytes: dbBytes},
		{Key: StorageBackups, Path: data, Bytes: backupBytes},
		{Key: StorageRepos, Path: filepath.Join(data, "repos"), Bytes: dirSize(filepath.Join(data, "repos"))},
		{Key: StorageWorktrees, Path: filepath.Join(data, "work"), Bytes: dirSize(filepath.Join(data, "work"))},
		{Key: StorageScratch, Path: filepath.Join(data, "scratch"), Bytes: dirSize(filepath.Join(data, "scratch"))},
		{Key: StorageAccounts, Path: m.Cfg.AccountsRoot(), Bytes: dirSize(m.Cfg.AccountsRoot())},
	}
	for _, c := range u.Categories {
		u.TotalBytes += c.Bytes
	}
	return u
}

// CleanupStorage prunes old backups and sweeps the eligible worktrees now, with the same rules as the automatic
// passes (the node is running, so it started cleanly).
func (m *Manager) CleanupStorage(ctx context.Context) StorageCleanup {
	c := StorageCleanup{At: m.clk.Now().UnixMilli()}
	c.Backups = m.Deploy.PruneBackups(ctx)
	c.Worktrees = m.SweepWorktrees(ctx)
	c.BytesFreed = c.Backups.Bytes + c.Worktrees.BytesFreed
	return c
}
