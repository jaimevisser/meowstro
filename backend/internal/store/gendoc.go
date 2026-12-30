package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

// SchemaDoc renders the generated table list of docs/data-model.md (section "data-model-tables"): every table of a
// freshly migrated database (sqlite_master), with its columns in declaration order. Shadow tables of virtual
// (FTS) tables are left out.
func SchemaDoc() (string, error) {
	dir, err := os.MkdirTemp("", "meowstro-schema-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	db, err := Open(filepath.Join(dir, "schema.db"))
	if err != nil {
		return "", err
	}
	defer db.Close()
	ctx := context.Background()
	type table struct{ name, sql string }
	var tables []table
	rows, err := db.QueryContext(ctx, `SELECT name, COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var t table
		if err := rows.Scan(&t.name, &t.sql); err != nil {
			rows.Close()
			return "", err
		}
		tables = append(tables, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	var virtual []string
	for _, t := range tables {
		if strings.HasPrefix(strings.ToUpper(t.sql), "CREATE VIRTUAL TABLE") {
			virtual = append(virtual, t.name)
		}
	}
	shadow := func(name string) bool {
		for _, v := range virtual {
			if strings.HasPrefix(name, v+"_") {
				return true
			}
		}
		return false
	}
	var cells [][]string
	for _, t := range tables {
		if shadow(t.name) {
			continue
		}
		cols, err := tableColumns(ctx, db, t.name)
		if err != nil {
			return "", err
		}
		name := docgen.Code(t.name)
		if strings.HasPrefix(strings.ToUpper(t.sql), "CREATE VIRTUAL TABLE") {
			name += " (virtual)"
		}
		cells = append(cells, []string{name, strings.Join(cols, ", ")})
	}
	return docgen.Table([]string{"Table", "Columns"}, cells), nil
}

// tableColumns describes the columns of one table: `name` type, with pk / not null flags.
func tableColumns(ctx context.Context, db *DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, type, "notnull", pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, typ string
		var notNull, pk int
		if err := rows.Scan(&name, &typ, &notNull, &pk); err != nil {
			return nil, err
		}
		c := docgen.Code(name)
		if typ != "" {
			c += " " + strings.ToLower(typ)
		}
		if pk > 0 {
			c += " pk"
		} else if notNull > 0 {
			c += " not null"
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SyncDoc renders the generated sync tables of docs/sync.md (section "sync-tables") from the oplog registry:
// the synced tables in apply order, then the tables that do not sync, with the reason.
func SyncDoc() string {
	var synced [][]string
	for _, t := range syncTables {
		mode := "shared (LWW)"
		if t.Owned {
			mode = "owned (pointer)"
		}
		var notes []string
		if t.Filter != "" {
			notes = append(notes, "rows: "+docgen.Code(fmt.Sprintf(t.Filter, t.Name)))
		}
		if ex := syncExcluded[t.Name]; len(ex) > 0 {
			notes = append(notes, "not synced: "+codeList(ex))
		}
		if len(t.Redact) > 0 {
			var rc []string
			for c := range t.Redact {
				rc = append(rc, c)
			}
			sort.Strings(rc)
			notes = append(notes, "redacted: "+codeList(rc))
		}
		if t.HistCol != "" {
			notes = append(notes, "history: "+docgen.Code(t.HistCol))
		}
		synced = append(synced, []string{docgen.Code(t.Name), mode, codeList(t.pkCols()), strings.Join(notes, "; ")})
	}
	var names []string
	for n := range syncNotSynced {
		names = append(names, n)
	}
	sort.Strings(names)
	local := make([][]string, len(names))
	for i, n := range names {
		local[i] = []string{docgen.Code(n), syncNotSynced[n]}
	}
	return "Synced (oplog registry, apply order):\n\n" + docgen.Table([]string{"Table", "Mode", "Key", "Notes"}, synced) +
		"\nNot synced:\n\n" + docgen.Table([]string{"Table", "Why"}, local)
}

func codeList(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = docgen.Code(s)
	}
	return strings.Join(out, ", ")
}
