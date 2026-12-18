package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// KnowledgeEntry is one log line of the memory repo (see docs/data-model.md "Memory repo").
type KnowledgeEntry struct {
	ID      string `json:"id"`
	TS      int64  `json:"ts"`
	Date    string `json:"date"`
	Cat     string `json:"cat"`
	Project string `json:"project"` // folder name in the store; the API swaps it for the project id
	Scope   string `json:"scope"`
	Text    string `json:"text"`
	File    string `json:"-"`
	Line    int    `json:"-"`
}

// KnowledgeManual is a manual as indexed for search.
type KnowledgeManual struct{ Name, Description, Body string }

// KnowledgeFilter selects log entries. Project is a folder name; HasProject says it must match.
type KnowledgeFilter struct {
	HasProject bool
	Project    string
	Scope      string
	Cat        string
	Q          string
	Before     string
	Limit      int
}

// ErrBadCursor: a paging cursor that does not decode.
var ErrBadCursor = errors.New("bad cursor")

func knowledgeTitle(e KnowledgeEntry) string { return e.Date + " [" + e.Cat + "]" }

func insertKnowledgeEntry(ctx context.Context, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, e KnowledgeEntry) error {
	if _, err := x.ExecContext(ctx, `INSERT OR REPLACE INTO knowledge_entry(id,ts,date,cat,project,scope,text,file,line) VALUES(?,?,?,?,?,?,?,?,?)`,
		e.ID, e.TS, e.Date, e.Cat, e.Project, e.Scope, e.Text, e.File, e.Line); err != nil {
		return err
	}
	if _, err := x.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE kind='log' AND ref_id=?`, e.ID); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, `INSERT INTO knowledge_fts(kind,ref_id,title,body) VALUES('log',?,?,?)`, e.ID, knowledgeTitle(e), e.Text)
	return err
}

// KnowledgeRebuild replaces the whole index with what is on disk.
func (db *DB) KnowledgeRebuild(ctx context.Context, entries []KnowledgeEntry, manuals []KnowledgeManual) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM knowledge_entry`, `DELETE FROM knowledge_fts`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	for _, e := range entries {
		if err := insertKnowledgeEntry(ctx, tx, e); err != nil {
			return err
		}
	}
	for _, m := range manuals {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_fts(kind,ref_id,title,body) VALUES('manual',?,?,?)`, m.Name, m.Name, m.Description+"\n"+m.Body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// KnowledgeAddEntry indexes one new log line.
func (db *DB) KnowledgeAddEntry(ctx context.Context, e KnowledgeEntry) error {
	return insertKnowledgeEntry(ctx, db, e)
}

// KnowledgeIndexManual adds or replaces a manual in the search index.
func (db *DB) KnowledgeIndexManual(ctx context.Context, m KnowledgeManual) error {
	if err := db.KnowledgeDropManual(ctx, m.Name); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO knowledge_fts(kind,ref_id,title,body) VALUES('manual',?,?,?)`, m.Name, m.Name, m.Description+"\n"+m.Body)
	return err
}

func (db *DB) KnowledgeDropManual(ctx context.Context, name string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE kind='manual' AND ref_id=?`, name)
	return err
}

func encodeCursor(e KnowledgeEntry) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d|%s", e.TS, e.Line, e.File)))
}

// DecodeCursor checks a paging cursor.
func DecodeCursor(s string) (int64, int, string, error) { return decodeCursor(s) }

func decodeCursor(s string) (ts int64, line int, file string, err error) {
	b, e := base64.RawURLEncoding.DecodeString(s)
	if e != nil {
		return 0, 0, "", ErrBadCursor
	}
	p := strings.SplitN(string(b), "|", 3)
	if len(p) != 3 {
		return 0, 0, "", ErrBadCursor
	}
	ts, e1 := strconv.ParseInt(p[0], 10, 64)
	line, e2 := strconv.Atoi(p[1])
	if e1 != nil || e2 != nil || p[2] == "" {
		return 0, 0, "", ErrBadCursor
	}
	return ts, line, p[2], nil
}

// KnowledgeLogs lists entries newest first. next is the cursor of the following page ("" on the last page).
func (db *DB) KnowledgeLogs(ctx context.Context, f KnowledgeFilter) (out []KnowledgeEntry, next string, err error) {
	where, args := []string{"1=1"}, []any{}
	if f.Scope == "general" {
		where = append(where, "scope='general'")
	} else {
		if f.Scope == "project" {
			where = append(where, "scope='project'")
		}
		if f.HasProject {
			where = append(where, "project=?")
			args = append(args, f.Project)
		}
	}
	if f.Cat != "" {
		where = append(where, "cat=?")
		args = append(args, f.Cat)
	}
	if fq := ftsQuery(f.Q); fq != "" {
		where = append(where, `id IN (SELECT ref_id FROM knowledge_fts WHERE kind='log' AND knowledge_fts MATCH ?)`)
		args = append(args, "body : ("+fq+")")
	}
	if f.Before != "" {
		ts, line, file, err := decodeCursor(f.Before)
		if err != nil {
			return nil, "", err
		}
		where = append(where, `(ts<? OR (ts=? AND (file<? OR (file=? AND line<?))))`)
		args = append(args, ts, ts, file, file, line)
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	args = append(args, f.Limit+1)
	rows, err := db.QueryContext(ctx, `SELECT id,ts,date,cat,project,scope,text,file,line FROM knowledge_entry WHERE `+strings.Join(where, " AND ")+` ORDER BY ts DESC, file DESC, line DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out = []KnowledgeEntry{}
	for rows.Next() {
		var e KnowledgeEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Date, &e.Cat, &e.Project, &e.Scope, &e.Text, &e.File, &e.Line); err != nil {
			return nil, "", err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(out) > f.Limit {
		out = out[:f.Limit]
		next = encodeCursor(out[len(out)-1])
	}
	return out, next, nil
}

// KnowledgeCats lists the cat names that logged, optionally within one project folder.
func (db *DB) KnowledgeCats(ctx context.Context, hasProject bool, project string) ([]string, error) {
	q, args := `SELECT DISTINCT cat FROM knowledge_entry`, []any{}
	if hasProject {
		q += ` WHERE project=? AND scope='project'`
		args = append(args, project)
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY cat COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// KnowledgeSearch finds log lines and manuals for the search tool and endpoint.
func (db *DB) knowledgeSearch(ctx context.Context, fq string, limit int) []SearchHit {
	rows, err := db.QueryContext(ctx, `SELECT kind,ref_id,title,snippet(knowledge_fts,3,'[',']','…',12) FROM knowledge_fts WHERE knowledge_fts MATCH ? ORDER BY rank LIMIT ?`, fq, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if rows.Scan(&h.Kind, &h.RefID, &h.Title, &h.Snippet) == nil {
			out = append(out, h)
		}
	}
	return out
}

// KnowledgeReplaceFile replaces the index rows of one log file with entries (none = the file is gone).
func (db *DB) KnowledgeReplaceFile(ctx context.Context, file string, entries []KnowledgeEntry) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE kind='log' AND ref_id IN (SELECT id FROM knowledge_entry WHERE file=?)`, file); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_entry WHERE file=?`, file); err != nil {
		return err
	}
	for _, e := range entries {
		if err := insertKnowledgeEntry(ctx, tx, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}
