package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
)

// RepairReport says what Repair changed.
type RepairReport struct {
	Repos, Worktrees int      // stored paths that were pointed at the current data dir
	OldRoots         []string // data dirs the stored paths used to point at
}

// Repair fixes a data directory that was moved or restored by hand (copy, rsync, Docker volume remount, backup restore).
// Repos and worktrees live at <data>/repos/<project>.git and <data>/work/<project>/<cat> (the names stored in the paths),
// so any stored path that points elsewhere is rewritten when the expected location exists. Git's worktree links are then repaired in both
// directions and Claude's per-directory session folders follow the move. It is idempotent and cheap, so serve runs it at
// every start, and it never touches a path whose expected location is missing.
func Repair(data string) (RepairReport, error) {
	var rep RepairReport
	dbPath := filepath.Join(data, "meowstro.db")
	if _, err := os.Stat(dbPath); err != nil {
		return rep, nil // fresh node, nothing stored yet
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return rep, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var node string
	if db.QueryRow(`SELECT value FROM setting WHERE key='node_id'`).Scan(&node) != nil {
		return rep, nil // never started: no node identity yet
	}
	roots := map[string]bool{}
	// stale reports whether a stored path must move to want, and remembers the data dir it used to live in.
	stale := func(stored, want, rel string) bool {
		if stored == want || !exists(want) {
			return false
		}
		if root, ok := strings.CutSuffix(stored, string(filepath.Separator)+rel); ok && root != "" {
			roots[root] = true
		}
		return true
	}

	type item struct{ id1, id2, stored string }
	load := func(q string) ([]item, error) {
		rows, err := db.Query(q, node)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id1, &it.id2, &it.stored) == nil {
				out = append(out, it)
			}
		}
		return out, rows.Err()
	}

	repos, err := load(`SELECT project_id, '', repo_path FROM project_replica WHERE node_id=?`)
	if err != nil {
		return rep, err
	}
	for _, r := range repos {
		rel := filepath.Join("repos", filepath.Base(r.stored)) // the stored name is the source of truth, not the id
		if stale(r.stored, filepath.Join(data, rel), rel) {
			if _, err := db.Exec(`UPDATE project_replica SET repo_path=? WHERE project_id=? AND node_id=?`, filepath.Join(data, rel), r.id1, node); err != nil {
				return rep, err
			}
			rep.Repos++
		}
	}
	// id1 is the worktree id; the folder is work/<project>/<cat> (names, or ids in a layout that was not migrated yet)
	wts, err := load(`SELECT id, '', path FROM worktree WHERE node_id=? AND agent_id IS NOT NULL`)
	if err != nil {
		return rep, err
	}
	for _, w := range wts {
		rel := filepath.Join("work", filepath.Base(filepath.Dir(w.stored)), filepath.Base(w.stored))
		if stale(w.stored, filepath.Join(data, rel), rel) {
			if _, err := db.Exec(`UPDATE worktree SET path=? WHERE id=?`, filepath.Join(data, rel), w.id1); err != nil {
				return rep, err
			}
			rep.Worktrees++
		}
	}
	// The git links can be stale even when the database is right (a copied tree), so always relink.
	repairGit(db)
	for r := range roots {
		rep.OldRoots = append(rep.OldRoots, r)
		_ = renameClaudeSessions(db, r, data)
	}
	return rep, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
