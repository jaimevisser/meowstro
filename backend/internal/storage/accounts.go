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
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// AccountsMarker is written inside a migrated accounts dir (its presence says "copied and verified").
const AccountsMarker = ".meowstro-migrated-from"

// AccountsMigration describes a finished copy.
type AccountsMigration struct {
	From  string `json:"from"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
	At    int64  `json:"at"`
}

// MigrateAccounts copies the provider account homes from oldDir to newDir once. It is crash safe: the copy goes to
// newDir+".migrating", is verified (same entries, types, sizes, modes, symlink targets), gets a marker file and is
// then renamed into place, so newDir either does not exist or is complete. oldDir is never modified or deleted.
// It does nothing (false, nil) when the dirs are the same, newDir already exists or oldDir does not. No file
// contents are ever logged.
func MigrateAccounts(oldDir, newDir string) (bool, error) {
	if oldDir == newDir || oldDir == "" || newDir == "" {
		return false, nil
	}
	if _, err := os.Lstat(newDir); err == nil {
		return false, nil
	}
	if fi, err := os.Stat(oldDir); err != nil || !fi.IsDir() {
		return false, nil
	}
	if rel, err := filepath.Rel(oldDir, newDir); err == nil && !strings.HasPrefix(rel, "..") {
		return false, errors.New("the new accounts folder cannot be inside the old one")
	}
	tmp := newDir + ".migrating"
	if err := os.RemoveAll(tmp); err != nil { // leftover of a crashed attempt
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(newDir), 0o755); err != nil {
		return false, err
	}
	fail := func(err error) (bool, error) {
		os.RemoveAll(tmp)
		return false, err
	}
	if err := copyTreeMeta(oldDir, tmp); err != nil {
		return fail(fmt.Errorf("copying account homes: %w", err))
	}
	files, bytes, err := verifyTree(oldDir, tmp)
	if err != nil {
		return fail(fmt.Errorf("verifying the copy: %w", err))
	}
	b, _ := json.Marshal(AccountsMigration{From: oldDir, Files: files, Bytes: bytes, At: time.Now().UnixMilli()})
	if err := os.WriteFile(filepath.Join(tmp, AccountsMarker), b, 0o600); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp, newDir); err != nil {
		return fail(err)
	}
	slog.Info("account homes copied to the data folder; the old folder was left untouched and can be removed once everything works",
		"from", oldDir, "to", newDir, "files", files, "bytes", bytes)
	return true, nil
}

// copyTreeMeta copies a tree keeping modes, symlinks and mtimes. Sockets, pipes and devices are skipped.
func copyTreeMeta(src, dst string) error {
	type dirMeta struct {
		path string
		mode fs.FileMode
		mod  time.Time
	}
	var dirs []dirMeta
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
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
			if err := os.MkdirAll(out, 0o700); err != nil { // writable while filling; the real mode is set afterwards
				return err
			}
			dirs = append(dirs, dirMeta{out, info.Mode().Perm(), info.ModTime()})
			return nil
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			o, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(o, in); err != nil {
				o.Close()
				return err
			}
			if err := o.Close(); err != nil {
				return err
			}
			if err := os.Chmod(out, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chtimes(out, info.ModTime(), info.ModTime())
		default:
			return nil // socket, pipe, device
		}
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- { // children first, so setting a mode or time does not disturb them
		if err := os.Chmod(dirs[i].path, dirs[i].mode); err != nil {
			return err
		}
		if err := os.Chtimes(dirs[i].path, dirs[i].mod, dirs[i].mod); err != nil {
			return err
		}
	}
	return nil
}

type entryInfo struct {
	kind   string // d | f | l
	size   int64
	mode   fs.FileMode
	target string
}

func listTree(root string) (map[string]entryInfo, error) {
	m := map[string]entryInfo{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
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
			m[rel] = entryInfo{kind: "l", target: t}
		case d.IsDir():
			m[rel] = entryInfo{kind: "d", mode: info.Mode().Perm()}
		case info.Mode().IsRegular():
			m[rel] = entryInfo{kind: "f", size: info.Size(), mode: info.Mode().Perm()}
		}
		return nil
	})
	return m, err
}

// verifyTree checks that dst holds exactly the regular files, dirs and symlinks of src with the same sizes, modes
// and link targets; it returns the file count and total size.
func verifyTree(src, dst string) (int, int64, error) {
	a, err := listTree(src)
	if err != nil {
		return 0, 0, err
	}
	b, err := listTree(dst)
	if err != nil {
		return 0, 0, err
	}
	if len(a) != len(b) {
		return 0, 0, fmt.Errorf("entry count differs: %d vs %d", len(a), len(b))
	}
	var names []string
	for k := range a {
		names = append(names, k)
	}
	sort.Strings(names)
	files, bytes := 0, int64(0)
	for _, k := range names {
		x, y := a[k], b[k]
		if x != y {
			return 0, 0, fmt.Errorf("entry %q differs", k)
		}
		if x.kind == "f" {
			files++
			bytes += x.size
		}
	}
	return files, bytes, nil
}

// FixAccountHomes re-points account_node.home_path rows that still start with oldRoot to newRoot. It only acts when
// newRoot holds a completed migration (the marker), and is safe to run on every start.
func FixAccountHomes(db *sql.DB, oldRoot, newRoot string) (int64, error) {
	if oldRoot == "" || oldRoot == newRoot {
		return 0, nil
	}
	if _, err := os.Stat(filepath.Join(newRoot, AccountsMarker)); err != nil {
		return 0, nil
	}
	res, err := db.Exec(`UPDATE account_node SET home_path=? || substr(home_path, ?) WHERE substr(home_path,1,?)=?`,
		newRoot, len(oldRoot)+1, len(oldRoot)+1, oldRoot+string(filepath.Separator))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// reloginMarker records that the post-migration login check ran (it runs once per migration).
const reloginMarker = ".meowstro-relogin-checked"

// MarkLoginsLoggedOut runs once after a migration of the account homes: Claude Code on macOS keeps its browser-login
// credential in the keychain under a name derived from the config dir path, so after the homes moved a login-based
// account cannot be confirmed any more. Such accounts (credential kind login, not a local model) whose home under
// accountsRoot has no credentials file are set to logged_out so the UI asks for a new login. Keychain entries are
// never read or edited. Returns the labels of the accounts that were marked.
func MarkLoginsLoggedOut(db *sql.DB, accountsRoot string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(accountsRoot, AccountsMarker)); err != nil {
		return nil, nil // no migration happened here
	}
	if _, err := os.Stat(filepath.Join(accountsRoot, reloginMarker)); err == nil {
		return nil, nil // already checked
	}
	rows, err := db.Query(`SELECT an.account_id, an.node_id, an.home_path, pa.label FROM account_node an JOIN provider_account pa ON pa.id=an.account_id
		WHERE an.status='ready' AND pa.credential_kind='login' AND pa.protocol NOT IN ('local-llm','fake')`)
	if err != nil {
		return nil, err
	}
	type row struct{ id, node, home, label string }
	var todo []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.node, &r.home, &r.label) == nil && strings.HasPrefix(r.home, accountsRoot+string(filepath.Separator)) {
			if _, err := os.Stat(filepath.Join(r.home, ".claude", ".credentials.json")); err != nil { // credential not confirmable
				todo = append(todo, r)
			}
		}
	}
	rows.Close()
	var labels []string
	for _, r := range todo {
		if _, err := db.Exec(`UPDATE account_node SET status='logged_out' WHERE account_id=? AND node_id=?`, r.id, r.node); err != nil {
			return labels, err
		}
		labels = append(labels, r.label)
	}
	if err := os.WriteFile(filepath.Join(accountsRoot, reloginMarker), nil, 0o600); err != nil {
		return labels, err
	}
	return labels, nil
}
