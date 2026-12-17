package storage

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jaimevisser/meowstro/backend/internal/dirname"
)

// NamesReport says what MigrateNames moved.
type NamesReport struct{ Repos, Worktrees, Scratch int }

// MigrateNames renames the id-named folders of the old layout to the names the user sees:
//
//	repos/<project-id>.git        -> repos/<project>.git
//	work/<project-id>/<agent-id>  -> work/<project>/<cat>
//	scratch/<agent-id>            -> scratch/<project>/<cat>  (scratch/_no-project/<cat> without a project)
//
// It updates the stored paths (worktree.path, project_replica.repo_path, the agent setting scratch_dir), relinks git and
// moves Claude's per-directory session folders so resumed cats keep their history. Idempotent: only folders still at an
// id-named location move. Nothing is overwritten or deleted (a taken name gets -2, -3, ...; emptied id folders are removed).
// Run it at start, before any cat does. The database is backed up to meowstro.db.pre-names first when there is work to do.
func MigrateNames(data string, db *sql.DB) (NamesReport, error) {
	var rep NamesReport
	var node string
	if db.QueryRow(`SELECT value FROM setting WHERE key='node_id'`).Scan(&node) != nil {
		return rep, nil
	}
	type repo struct{ pid, name, path string }
	type wt struct{ id, pid, aid, path string }
	type cat struct {
		id, name, pid, settings string
	}
	var repos []repo
	var wts []wt
	var cats []cat
	q := func(query string, args []any, scan func(*sql.Rows) error) error {
		rows, err := db.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := q(`SELECT r.project_id, p.name, r.repo_path FROM project_replica r JOIN project p ON p.id=r.project_id WHERE r.node_id=?`, []any{node}, func(r *sql.Rows) error {
		var x repo
		err := r.Scan(&x.pid, &x.name, &x.path)
		repos = append(repos, x)
		return err
	}); err != nil {
		return rep, err
	}
	if err := q(`SELECT id, project_id, COALESCE(agent_id,''), path FROM worktree WHERE node_id=? AND agent_id IS NOT NULL ORDER BY created_at`, []any{node}, func(r *sql.Rows) error {
		var x wt
		err := r.Scan(&x.id, &x.pid, &x.aid, &x.path)
		wts = append(wts, x)
		return err
	}); err != nil {
		return rep, err
	}
	if err := q(`SELECT id, name, COALESCE(project_id,''), settings FROM agent WHERE node_id=? ORDER BY created_at`, []any{node}, func(r *sql.Rows) error {
		var x cat
		err := r.Scan(&x.id, &x.name, &x.pid, &x.settings)
		cats = append(cats, x)
		return err
	}); err != nil {
		return rep, err
	}
	catName := map[string]string{}
	for _, c := range cats {
		catName[c.id] = c.name
	}

	reposDir, workDir, scratchDir := filepath.Join(data, "repos"), filepath.Join(data, "work"), filepath.Join(data, "scratch")
	// what is still at an id-named location
	legacyRepo := func(r repo) bool { return r.path == filepath.Join(reposDir, r.pid+".git") && exists(r.path) }
	legacyWT := func(w wt) bool { return w.path == filepath.Join(workDir, w.pid, w.aid) && exists(w.path) }
	legacyScratch := func(c cat) bool {
		return exists(filepath.Join(scratchDir, c.id)) && scratchRel(c.settings) == ""
	}
	pending := false
	for _, r := range repos {
		pending = pending || legacyRepo(r)
	}
	for _, w := range wts {
		pending = pending || legacyWT(w)
	}
	for _, c := range cats {
		pending = pending || legacyScratch(c)
	}
	if !pending {
		return rep, nil
	}
	if backup := filepath.Join(data, "meowstro.db.pre-names"); !exists(backup) {
		if _, err := db.Exec(`VACUUM INTO ?`, backup); err != nil {
			slog.Warn("names migration: database backup failed, continuing", "err", err)
		}
	}

	// move renames old to a free <parent>/<name><suffix> (claimed with Mkdir, so it is never an existing folder).
	move := func(old, parent, name, suffix string) (string, bool) {
		dst, err := dirname.Claim(parent, name, suffix)
		if err != nil {
			slog.Warn("names migration: no free name", "from", old, "err", err)
			return "", false
		}
		// the claim only reserved the name; Go's Rename refuses an existing directory, so release it (it is empty) first
		os.Remove(dst)
		if err := os.Rename(old, dst); err != nil {
			slog.Warn("names migration: rename failed", "from", old, "to", dst, "err", err)
			return "", false
		}
		slog.Info("data folder renamed", "from", old, "to", dst)
		return dst, true
	}
	type moved struct{ from, to string }
	var sessions []moved
	projDir := map[string]string{} // project id -> folder name used under repos/, work/, scratch/
	for _, r := range repos {
		if exists(r.path) && !legacyRepo(r) {
			projDir[r.pid] = trimGit(filepath.Base(r.path))
		}
	}
	for _, r := range repos {
		if !legacyRepo(r) {
			continue
		}
		dst, ok := move(r.path, reposDir, dirname.Safe(r.name, "project"), ".git")
		if !ok {
			continue
		}
		if _, err := db.Exec(`UPDATE project_replica SET repo_path=? WHERE project_id=? AND node_id=?`, dst, r.pid, node); err != nil {
			_ = os.Rename(dst, r.path)
			return rep, err
		}
		projDir[r.pid] = trimGit(filepath.Base(dst))
		rep.Repos++
	}
	for _, w := range wts {
		pd := projDir[w.pid]
		if !legacyWT(w) || pd == "" {
			continue
		}
		dst, ok := move(w.path, filepath.Join(workDir, pd), dirname.Safe(catName[w.aid], "cat"), "")
		if !ok {
			continue
		}
		if _, err := db.Exec(`UPDATE worktree SET path=? WHERE id=?`, dst, w.id); err != nil {
			_ = os.Rename(dst, w.path)
			return rep, err
		}
		sessions = append(sessions, moved{w.path, dst})
		rep.Worktrees++
	}
	for _, c := range cats {
		if !legacyScratch(c) {
			continue
		}
		pd := NoProject
		if p := projDir[c.pid]; p != "" {
			pd = p
		}
		old := filepath.Join(scratchDir, c.id)
		dst, ok := move(old, filepath.Join(scratchDir, pd), dirname.Safe(c.name, "cat"), "")
		if !ok {
			continue
		}
		set := map[string]any{}
		_ = json.Unmarshal([]byte(c.settings), &set)
		set["scratch_dir"] = pd + "/" + filepath.Base(dst)
		raw, _ := json.Marshal(set)
		if _, err := db.Exec(`UPDATE agent SET settings=? WHERE id=?`, string(raw), c.id); err != nil {
			_ = os.Rename(dst, old)
			return rep, err
		}
		sessions = append(sessions, moved{old, dst})
		rep.Scratch++
	}
	// emptied id-named project folders under work/ (os.Remove only removes empty directories)
	for _, r := range repos {
		_ = os.Remove(filepath.Join(workDir, r.pid))
	}
	repairGit(db)
	for _, s := range sessions {
		_ = renameClaudeSessions(db, s.from, s.to)
	}
	return rep, nil
}

// NoProject is the scratch parent of cats without a project.
const NoProject = "_no-project"

func trimGit(n string) string {
	if len(n) > 4 && n[len(n)-4:] == ".git" {
		return n[:len(n)-4]
	}
	return n
}

func scratchRel(settings string) string {
	var s struct {
		Dir string `json:"scratch_dir"`
	}
	_ = json.Unmarshal([]byte(settings), &s)
	return s.Dir
}
