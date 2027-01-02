package core

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// rawOutbound are the store methods that persist cat or user text; only the sink (outbound.go) may call them.
var rawOutbound = map[string]bool{"Index": true, "AddMessage": true, "AddMessageFrom": true, "AddMessageDelivery": true,
	"AppendTaskOutput": true, "CreateFeedItem": true}

// rawEvents are the bus events whose payload is cat text (message.delta) or announces stored text (task.output).
var rawEvents = map[string]bool{"message.delta": true, "task.output": true}

// TestOutboundOnlyThroughSink: a write of cat/user text that bypasses the sink must opt out explicitly with an
// `outbound:raw <reason>` comment on the line or the line above. New paths are masked by default this way.
func TestOutboundOnlyThroughSink(t *testing.T) {
	t.Parallel()
	var bad []string
	for _, root := range []string{".", "../api", "../mcp"} {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if root == "." && path == "outbound.go" {
				return nil // the sink itself
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			optOut := map[int]bool{}
			for _, cg := range f.Comments {
				for _, c := range cg.List {
					if strings.Contains(c.Text, "outbound:raw") {
						l := fset.Position(c.Pos()).Line
						optOut[l], optOut[l+1] = true, true
					}
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				what := ""
				switch {
				case rawOutbound[sel.Sel.Name] && isStoreExpr(sel.X):
					what = "store." + sel.Sel.Name
				case sel.Sel.Name == "Publish" && len(call.Args) > 0:
					if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if ev, _ := strconv.Unquote(lit.Value); rawEvents[ev] {
							what = "Publish(" + lit.Value + ")"
						}
					}
				}
				if what == "" {
					return true
				}
				pos := fset.Position(call.Pos())
				if !optOut[pos.Line] {
					bad = append(bad, fmt.Sprintf("%s:%d: %s outside the outbound sink", filepath.ToSlash(filepath.Join("internal/core", path)), pos.Line, what))
				}
				return true
			})
			return nil
		})
	}
	if len(bad) > 0 {
		t.Fatalf("cat/user text must go through the outbound sink (core/outbound.go), or the line must say `// outbound:raw <reason>`:\n%s", strings.Join(bad, "\n"))
	}
}

// isStoreExpr: x.DB, DB or db (the store handle as core, api and mcp name it).
func isStoreExpr(x ast.Expr) bool {
	switch v := x.(type) {
	case *ast.SelectorExpr:
		return v.Sel.Name == "DB"
	case *ast.Ident:
		return v.Name == "DB" || v.Name == "db"
	}
	return false
}

// TestOutboundSinkMasksEveryPath drives every sink path with a vault value of the cat's project and checks that the
// value is in no table (search index, transcript, task output, feed) and no published event (message.delta,
// task.output, feed.created, message.created), and that the MCP sink and the issue-comment mask replace it.
func TestOutboundSinkMasksEveryPath(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	const val = "OUTBOUND-SECRET-VALUE-7c1d9e"
	const marker = "‹secret:OUT_KEY›"
	p, err := m.DB.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	name := "OUT_KEY"
	if _, err := m.Vault.Create(ctx, p.ID, vault.Input{Name: &name, Value: ptr(val)}); err != nil {
		t.Fatal(err)
	}
	acc, err := m.DB.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.DB.CreateAgent(ctx, store.Agent{Name: "k", Kind: "agent", NodeID: m.NodeID, AccountID: acc.ID, ProjectID: p.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	evs, stop := m.Bus.Subscribe()
	defer stop()
	half := len(val) / 2

	// search index
	m.index(ctx, a, "agent", a.ID, "title "+val, "body "+val)
	m.indexProject(ctx, store.Project{ID: p.ID, Name: "proj " + val, UpstreamURL: "https://x/" + val})
	// transcript (stored and queued rows)
	m.addMessage(ctx, a, "assistant", []map[string]any{{"type": "text", "text": "said " + val}})
	m.addQueuedMessage(ctx, a, "user", "queued "+val, "")
	// message.delta, the value split across chunks
	d := m.delta(ctx, a)
	d.push("live " + val[:half])
	d.push(val[half:] + " end")
	d.close()
	// task output: streamed (split) and a relayed chunk of a placed task
	task, err := m.DB.CreateTask(ctx, store.Task{AgentID: a.ID, Name: "t", Command: "true", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tw := m.taskOutput(ctx, a, task.ID)
	tw.flush(func() []byte { return []byte("out " + val[:half]) })
	tw.final()
	tw.flush(func() []byte { return []byte(val[half:] + "\n") })
	m.taskChunk(ctx, a, task, []byte("relayed "+val+"\n"))
	// feed item (title and body) and its index entry
	if _, err := m.PostFeed(ctx, FeedSpec{AgentID: a.ID, Kind: "purr", Title: "title " + val, Body: "body " + val}); err != nil {
		t.Fatal(err)
	}
	// issue comment text (the issuesync service's Mask)
	if got := m.projectText(ctx, p.ID, "Outcome: "+val); got != "Outcome: "+marker {
		t.Errorf("issue comment text: %q", got)
	}
	// MCP call: args (raw and JSON-escaped), result, error/event text
	sink := m.SinkFor(ctx, a)
	args, _ := json.Marshal(map[string]string{"markdown": "key " + val})
	if got := string(sink.JSON(args)); strings.Contains(got, val) || !strings.Contains(got, marker) {
		t.Errorf("mcp args: %s", got)
	}
	if got := sink.Text(`{"text":"result ` + val + `"}`); strings.Contains(got, val) || !strings.Contains(got, marker) {
		t.Errorf("mcp result: %s", got)
	}
	if got := sink.Text("error: " + val); got != "error: "+marker {
		t.Errorf("mcp error: %s", got)
	}

	// nothing stored holds the value
	if hits := tablesWith(t, m, val); len(hits) > 0 {
		t.Errorf("value stored in %v", hits)
	}
	out, _, _ := m.DB.TaskOutput(ctx, task.ID, 0)
	if strings.Count(string(out), marker) != 2 {
		t.Errorf("task output: %q", out)
	}
	if n := countRows(t, m, `SELECT COUNT(*) FROM feed_item WHERE title LIKE ? AND body LIKE ?`, "%"+marker+"%", "%"+marker+"%"); n != 1 {
		t.Errorf("feed item not masked: %d", n)
	}
	// nothing published holds the value, and the masked delta arrived
	var deltas strings.Builder
	timeout := time.After(2 * time.Second)
	for done := false; !done; {
		select {
		case e := <-evs:
			if strings.Contains(string(e.Payload), val) {
				t.Errorf("value in event %s: %s", e.Type, e.Payload)
			}
			if e.Type == "message.delta" {
				var x struct{ Text string }
				json.Unmarshal(e.Payload, &x)
				deltas.WriteString(x.Text)
			}
		case <-timeout:
			done = true
		default:
			if strings.Contains(deltas.String(), " end") {
				done = true
			} else {
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	if deltas.String() != "live "+marker+" end" {
		t.Errorf("message.delta text: %q", deltas.String())
	}
}

// tablesWith lists table.column of every table that holds s as text (the sealed values table excluded).
func tablesWith(t *testing.T, m *Manager, s string) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := m.DB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	var hits []string
	for _, tb := range tables {
		if tb == "vault_secret_value" {
			continue
		}
		cr, err := m.DB.QueryContext(ctx, fmt.Sprintf(`SELECT name FROM pragma_table_info('%s')`, tb))
		if err != nil {
			continue
		}
		var cols []string
		for cr.Next() {
			var c string
			cr.Scan(&c)
			cols = append(cols, c)
		}
		cr.Close()
		for _, c := range cols {
			if countRows(t, m, fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE instr(CAST("%s" AS TEXT), ?)>0`, tb, c), s) > 0 {
				hits = append(hits, tb+"."+c)
			}
		}
	}
	return hits
}

func countRows(t *testing.T, m *Manager, q string, args ...any) int {
	t.Helper()
	var n int
	if err := m.DB.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		return 0
	}
	return n
}
