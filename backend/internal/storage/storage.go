// Package storage lets a node keep its data (SQLite, repos, worktrees, scratch dirs) in a user-chosen directory.
//
// A small pointer file in the fixed "state" directory records the chosen location, because the database that
// could store the setting lives inside the data directory itself. A move is requested through the pointer file
// and executed at the next start, before anything is opened, so no file is in use while it moves.
//
// Stays in the state directory: the pointer file and the local API token (the app looks for it there).
// The provider account homes live in <data>/accounts; a node that still has them in <state>/accounts copies them
// over once at start (see MigrateAccounts). Note: Claude Code on macOS keys its keychain credential on the config
// dir path, so after the move a browser-login account cannot be confirmed: MarkLoginsLoggedOut sets such accounts
// to logged_out once (the UI then asks for a new login; token accounts are unaffected, keychain entries are never
// touched) and the old folder is kept.
package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	_ "modernc.org/sqlite"
)

// Pointer is the persisted storage choice.
type Pointer struct {
	DataDir     string `json:"data_dir,omitempty"`     // chosen data dir; empty = the state dir itself
	PendingFrom string `json:"pending_from,omitempty"` // a move to DataDir is scheduled from here
	LastError   string `json:"last_error,omitempty"`
}

const pointerFile = "storage.json"

// Layout is the resolved set of directories for a running node.
type Layout struct {
	Data         string // SQLite, repos, work, scratch, node.key
	State        string // pointer, local token
	Accounts     string // provider account homes (<data>/accounts)
	OldAccounts  string // where they lived before (<state>/accounts); homes recorded there are re-pointed
	Configurable bool   // false when the data dir is forced by --data / MEOWSTRO_DATA
	LastError    string
}

// moved lists the entries of the data dir that travel with it.
var moved = []string{"meowstro.db", "meowstro.db-wal", "meowstro.db-shm", "node.key", "repos", "work", "scratch", "accounts"}

func readPointer(state string) Pointer {
	var p Pointer
	if b, err := os.ReadFile(filepath.Join(state, pointerFile)); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

func writePointer(state string, p Pointer) error {
	if err := os.MkdirAll(state, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return os.WriteFile(filepath.Join(state, pointerFile), b, 0o644)
}

// Resolve computes the layout. explicit data dirs (flag/env) bypass the pointer and cannot be changed from the UI.
// Otherwise a pending move recorded in the pointer is executed first.
func Resolve(defaultDir, explicitData string) Layout {
	if explicitData != "" {
		return Layout{Data: explicitData, State: explicitData, Accounts: filepath.Join(explicitData, "accounts")}
	}
	l := Layout{State: defaultDir, Accounts: filepath.Join(defaultDir, "accounts"), Configurable: true}
	p := readPointer(defaultDir)
	if p.PendingFrom != "" && p.DataDir != "" {
		if err := Move(p.PendingFrom, p.DataDir); err != nil {
			slog.Error("storage move failed; staying on the previous location", "from", p.PendingFrom, "to", p.DataDir, "err", err)
			p = Pointer{DataDir: p.PendingFrom, LastError: err.Error()}
			if p.DataDir == defaultDir {
				p.DataDir = ""
			}
		} else {
			slog.Info("storage moved", "from", p.PendingFrom, "to", p.DataDir)
			p = Pointer{DataDir: p.DataDir}
		}
		_ = writePointer(defaultDir, p)
	}
	l.Data = defaultDir
	if p.DataDir != "" {
		l.Data = p.DataDir
	}
	l.LastError = p.LastError
	// account homes (credentials, CLI memory) live with the data; a node that kept them in the state dir copies them over once
	l.Accounts = filepath.Join(l.Data, "accounts")
	l.OldAccounts = filepath.Join(defaultDir, "accounts")
	if _, err := MigrateAccounts(l.OldAccounts, l.Accounts); err != nil {
		slog.Error("account homes could not be moved to the data folder; staying on the old location", "from", l.OldAccounts, "to", l.Accounts, "err", err)
		l.Accounts = l.OldAccounts
		if l.LastError == "" {
			l.LastError = "account homes were not moved: " + err.Error()
		}
	}
	return l
}

// Validate checks a requested target and returns it cleaned and absolute.
func Validate(current, target string) (string, error) {
	if strings.HasPrefix(target, "~") {
		home, _ := os.UserHomeDir()
		target = filepath.Join(home, strings.TrimPrefix(target, "~"))
	}
	if !filepath.IsAbs(target) {
		return "", errors.New("the location must be an absolute path (or start with ~)")
	}
	target = filepath.Clean(target)
	if target == current {
		return "", errors.New("that is already the storage location")
	}
	if rel, err := filepath.Rel(current, target); err == nil && !strings.HasPrefix(rel, "..") {
		return "", errors.New("the new location cannot be inside the current one")
	}
	if rel, err := filepath.Rel(target, current); err == nil && !strings.HasPrefix(rel, "..") {
		return "", errors.New("the new location cannot contain the current one")
	}
	if ents, err := os.ReadDir(target); err == nil {
		if len(ents) > 0 {
			return "", errors.New("the folder exists and is not empty")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", fmt.Errorf("cannot create the folder: %w", err)
	}
	probe := filepath.Join(target, ".meowstro-write-test")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		return "", fmt.Errorf("the folder is not writable: %w", err)
	}
	os.Remove(probe)
	return target, nil
}

// Schedule records a move to target (executed at the next start). Pass the state dir and the current data dir.
func Schedule(state, current, target string) error {
	return writePointer(state, Pointer{DataDir: target, PendingFrom: current})
}

// ScheduleReset schedules moving back into the state dir (the default location).
func ScheduleReset(state, current string) error {
	return writePointer(state, Pointer{DataDir: state, PendingFrom: current})
}

// Move relocates the data entries from one directory to another and repairs everything that stores absolute paths.
func Move(from, to string) error {
	if from == to {
		return nil
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	var done []string
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = moveEntry(filepath.Join(to, done[i]), filepath.Join(from, done[i]))
		}
	}
	for _, name := range moved {
		src := filepath.Join(from, name)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := moveEntry(src, filepath.Join(to, name)); err != nil {
			rollback()
			return fmt.Errorf("moving %s: %w", name, err)
		}
		done = append(done, name)
	}
	if err := fixPaths(from, to); err != nil {
		rollback()
		return fmt.Errorf("updating stored paths: %w", err)
	}
	return nil
}

func moveEntry(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(t, out)
		case d.IsDir():
			return os.MkdirAll(out, info.Mode().Perm())
		default:
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			o, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(o, in); err != nil {
				o.Close()
				return err
			}
			return o.Close()
		}
	})
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// encodeClaude mirrors how Claude Code names per-directory session folders.
func encodeClaude(p string) string { return nonAlnum.ReplaceAllString(p, "-") }

// fixPaths rewrites absolute paths stored in the database, repairs git worktree links and renames Claude's
// per-directory session folders so conversations keep resuming.
func fixPaths(from, to string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(to, "meowstro.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`UPDATE worktree SET path=? || substr(path, ?) WHERE substr(path,1,?)=?`,
		`UPDATE project_replica SET repo_path=? || substr(repo_path, ?) WHERE substr(repo_path,1,?)=?`,
		`UPDATE account_node SET home_path=? || substr(home_path, ?) WHERE substr(home_path,1,?)=?`,
	} {
		if _, err := db.Exec(q, to, len(from)+1, len(from), from); err != nil {
			return err
		}
	}
	repairGit(db)
	return renameClaudeSessions(db, from, to)
}

// repairGit relinks every active worktree with its bare repo (git worktree repair fixes both directions).
func repairGit(db *sql.DB) {
	// git worktrees: the bare repos moved, so link both directions again
	rows, err := db.Query(`SELECT r.repo_path, w.path FROM worktree w JOIN project_replica r ON r.project_id=w.project_id `)
	if err != nil {
		return
	}
	byRepo := map[string][]string{}
	for rows.Next() {
		var repo, wt string
		if rows.Scan(&repo, &wt) == nil {
			byRepo[repo] = append(byRepo[repo], wt)
		}
	}
	rows.Close()
	for repo, wts := range byRepo {
		var live []string
		for _, w := range wts {
			if exists(w) {
				live = append(live, w)
			}
		}
		if len(live) == 0 || !exists(repo) {
			continue
		}
		wts = live
		args := append([]string{"-C", repo, "worktree", "repair"}, wts...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			slog.Warn("git worktree repair failed", "repo", repo, "err", err, "out", strings.TrimSpace(string(out)))
		}
	}
}

// renameClaudeSessions renames Claude's per-directory session folders that pointed into the old location.
func renameClaudeSessions(db *sql.DB, from, to string) error {
	homes, err := db.Query(`SELECT home_path FROM account_node WHERE home_path<>''`) // '' = a peer's login (synced, redacted)
	if err != nil {
		return err
	}
	defer homes.Close()
	oldEnc, newEnc := encodeClaude(from), encodeClaude(to)
	for homes.Next() {
		var home string
		if homes.Scan(&home) != nil {
			continue
		}
		dir := filepath.Join(home, ".claude", "projects")
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.Name() == oldEnc && !exists(filepath.Join(dir, newEnc)) {
				_ = os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, newEnc))
			} else if strings.HasPrefix(e.Name(), oldEnc+"-") {
				_ = os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, newEnc+strings.TrimPrefix(e.Name(), oldEnc)))
			}
		}
	}
	return nil
}
