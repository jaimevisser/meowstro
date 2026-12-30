package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

type vaultItem struct {
	ID          string  `json:"id"`
	ProjectID   *string `json:"project_id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Expose      bool    `json:"expose"`
	HasValue    bool    `json:"has_value"`
	UpdatedAt   int64   `json:"updated_at"`
}

// vaultCall is a call whose raw response body is returned too (to prove no value is ever in a response).
func (e *env) vaultCall(method, path string, body any, out any) (int, string) {
	e.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	code, raw := e.raw(method, "/api/v1"+path, "Bearer "+e.tok, b)
	if out != nil && code < 300 && code != 204 {
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return code, raw
}

// dbHasText reports the tables (and columns) of this node's database that contain s as text, excluding the sealed ones.
func (e *env) dbHasText(s string) []string {
	e.t.Helper()
	ctx := context.Background()
	rows, err := e.m.DB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		e.t.Fatal(err)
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
			continue // sealed with node.key
		}
		cr, err := e.m.DB.QueryContext(ctx, fmt.Sprintf(`SELECT name FROM pragma_table_info('%s')`, tb))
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
			if e.count(fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE instr(CAST("%s" AS TEXT), ?)>0`, tb, c), s) > 0 {
				hits = append(hits, tb+"."+c)
			}
		}
	}
	return hits
}

func TestVaultCRUDDeliveryAndRedaction(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "vp"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "other"}, &other)

	const (
		vGlobalOverlap = "GLOBAL-OVERLAP-VALUE-11aa"
		vProjOverlap   = "PROJECT-OVERLAP-VALUE-22bb"
		vOnlyGlobal    = "ONLY-GLOBAL-VALUE-33cc"
		vHidden        = "NOT-EXPOSED-VALUE-44dd"
		vSplit         = "SPLIT-ACROSS-VALUE-55ee"
		vOther         = "OTHER-PROJECT-VALUE-66ff"
		vShort         = "abc"
	)
	var all []string
	record := func(raw string) { all = append(all, raw) }
	create := func(project, name, val string, expose bool) vaultItem {
		var it vaultItem
		path := "/secrets"
		if project != "" {
			path += "?project=" + project
		}
		code, raw := e.vaultCall("POST", path, map[string]any{"name": name, "description": "d " + name, "expose": expose, "value": val, "mode": "auto"}, &it)
		record(raw)
		if code != 200 || it.ID == "" || it.Name != name || !it.HasValue || it.Expose != expose {
			t.Fatalf("create %s: %d %s", name, code, raw)
		}
		return it
	}
	gOverlap := create("", "OVERLAP_KEY", vGlobalOverlap, true)
	create("", "ONLY_GLOBAL", vOnlyGlobal, true)
	pOverlap := create(proj.ID, "OVERLAP_KEY", vProjOverlap, true)
	create(proj.ID, "HIDDEN_KEY", vHidden, false)
	create(proj.ID, "SPLIT_KEY", vSplit, true)
	create(proj.ID, "SHORT_KEY", vShort, true)
	create(other.ID, "OTHER_KEY", vOther, true)
	if gOverlap.ProjectID != nil || pOverlap.ProjectID == nil || *pOverlap.ProjectID != proj.ID {
		t.Fatalf("scopes: %+v %+v", gOverlap, pOverlap)
	}

	// validation
	for _, c := range []struct {
		path string
		body map[string]any
		want int
	}{
		{"/secrets", map[string]any{"name": "lower", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "1BAD", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "PATH", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "MEOWSTRO_X", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "GIT_ASKPASS", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "CLAUDE_CODE_X", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "ANTHROPIC_API_KEY", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "COPILOT_FOO", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "GITHUB_TOKEN", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "COPILOT_GITHUB_TOKEN", "value": "x"}, 400},
		{"/secrets", map[string]any{"name": "EMPTY_ONE", "value": ""}, 400},
		{"/secrets", map[string]any{"name": "OVERLAP_KEY", "value": "again"}, 409},
		{"/secrets?project=" + proj.ID, map[string]any{"name": "OVERLAP_KEY"}, 409},
		{"/secrets?project=nope", map[string]any{"name": "OK_NAME"}, 404},
	} {
		if code, raw := e.vaultCall("POST", c.path, c.body, nil); code != c.want {
			t.Errorf("POST %s %v: %d (want %d) %s", c.path, c.body, code, c.want, raw)
		}
	}
	// a secret without a value is allowed: has_value false until one is set
	var empty vaultItem
	e.vaultCall("POST", "/secrets?project="+other.ID, map[string]any{"name": "LATER_KEY"}, &empty)
	if empty.ID == "" || empty.HasValue {
		t.Fatalf("valueless secret: %+v", empty)
	}

	// lists: global = global only, ?project = that project's own; values never appear
	var glob, mine []vaultItem
	code, raw := e.vaultCall("GET", "/secrets", nil, &glob)
	record(raw)
	if code != 200 || len(glob) != 2 || glob[0].Name != "ONLY_GLOBAL" || glob[1].Name != "OVERLAP_KEY" || glob[1].ProjectID != nil {
		t.Fatalf("global list: %d %s", code, raw)
	}
	code, raw = e.vaultCall("GET", "/secrets?project="+proj.ID, nil, &mine)
	record(raw)
	if code != 200 || len(mine) != 4 {
		t.Fatalf("project list: %d %s", code, raw)
	}
	if code, _ := e.vaultCall("GET", "/secrets?project=nope", nil, nil); code != 404 {
		t.Fatalf("unknown project list: %d", code)
	}

	// update: metadata only keeps the value; a name never changes (400)
	var upd vaultItem
	code, raw = e.vaultCall("PUT", "/secrets/"+pOverlap.ID, map[string]any{"description": "changed"}, &upd)
	record(raw)
	if code != 200 || upd.Description != "changed" || !upd.HasValue || upd.Name != "OVERLAP_KEY" {
		t.Fatalf("update: %d %s", code, raw)
	}
	if code, _ := e.vaultCall("PUT", "/secrets/"+pOverlap.ID, map[string]any{"name": "SPLIT_KEY"}, nil); code != 400 {
		t.Fatalf("rename: %d", code)
	}
	if code, _ := e.vaultCall("PUT", "/secrets/"+pOverlap.ID, map[string]any{"name": "OVERLAP_KEY", "description": "same name is fine"}, nil); code != 200 {
		t.Fatalf("PUT with the unchanged name: %d", code)
	}
	if code, _ := e.vaultCall("PUT", "/secrets/"+pOverlap.ID, map[string]any{"value": ""}, nil); code != 400 {
		t.Fatalf("empty value on update: %d", code)
	}
	if code, _ := e.vaultCall("PUT", "/secrets/nope", map[string]any{"description": "x"}, nil); code != 404 {
		t.Fatalf("unknown id: %d", code)
	}

	// a cat of the project: env has project-over-global, no hidden, no other project's; output and transcript are redacted
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "tool list_secrets {}\n" +
			`tool task_start {"name":"env","command":"echo O=$OVERLAP_KEY G=$ONLY_GLOBAL H=${HIDDEN_KEY:-unset} X=${OTHER_KEY:-unset} S=$SHORT_KEY; printf 'SPLIT-ACROSS-'; sleep 1; echo VALUE-55ee"}`}, &ag)
	var tasks []store.Task
	eventually(t, "env task ends", func() bool {
		e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
		return len(tasks) == 1 && tasks[0].State != "running" && tasks[0].State != "queued"
	})
	var out struct{ Output string }
	e.must("GET", "/tasks/"+tasks[0].ID+"/output", nil, &out)
	for _, want := range []string{"O=‹secret:OVERLAP_KEY›", "G=‹secret:ONLY_GLOBAL›", "H=unset", "X=unset", "S=abc", "‹secret:SPLIT_KEY›"} {
		if !strings.Contains(out.Output, want) {
			t.Errorf("task output lacks %q: %q", want, out.Output)
		}
	}
	eventually(t, "cat idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})
	// the model says a value (assistant text) and the user pastes one: both are stored redacted
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say my key is " + vProjOverlap + " and " + vOnlyGlobal}, nil)
	eventually(t, "assistant text redacted", func() bool {
		return strings.Contains(e.transcript(ag.ID), "my key is ‹secret:OVERLAP_KEY› and ‹secret:ONLY_GLOBAL›")
	})
	tr := e.transcript(ag.ID)
	res := tr[strings.Index(tr, "tool_result"):]
	res = res[:strings.Index(res, "\n")]
	if strings.Contains(res, "HIDDEN_KEY") || strings.Contains(res, "OTHER_KEY") || !strings.Contains(res, "SHORT_KEY") {
		t.Errorf("list_secrets result: %s", res)
	}
	if !strings.Contains(tr, `\"scope\":\"project\"`) || !strings.Contains(tr, `\"scope\":\"global\"`) {
		t.Errorf("transcript: %s", tr)
	}
	record(tr)
	record(out.Output)

	// nothing but the sealed table holds a value: not the DB (events, messages, output, search), not any response
	for _, v := range []string{vGlobalOverlap, vProjOverlap, vOnlyGlobal, vHidden, vSplit, vOther} {
		if hits := e.dbHasText(v); len(hits) != 0 {
			t.Errorf("value %q in the database outside the sealed table: %v", v, hits)
		}
		for _, r := range all {
			if strings.Contains(r, v) {
				t.Errorf("value %q in a response/transcript/output: %.300s", v, r)
			}
		}
		if s := containsAny(e.logTexts(), []string{v}); s != "" {
			t.Errorf("value in the knowledge log: %s", s)
		}
	}

	// delete: gone from the list and from the cat's next env
	if code, _ := e.vaultCall("DELETE", "/secrets/"+gOverlap.ID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := e.vaultCall("DELETE", "/secrets/"+gOverlap.ID, nil, nil); code != 404 {
		t.Fatalf("second delete: %d", code)
	}
	if n := e.count(`SELECT COUNT(*) FROM vault_secret_value WHERE secret_id=?`, gOverlap.ID); n != 0 {
		t.Fatalf("sealed value survived the delete: %d", n)
	}
	// deleting a project removes its secrets
	e.must("DELETE", "/projects/"+other.ID, nil, nil)
	if n := e.count(`SELECT COUNT(*) FROM vault_secret WHERE project_id=?`, other.ID); n != 0 {
		t.Fatalf("project secrets survived the project: %d", n)
	}
}

// A vault value rotated on A reaches B as a new envelope; a delete on A removes it on B; a node removed from the mesh
// keeps nothing new.
func TestVaultRotationAndDeleteSync(t *testing.T) {
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var s vaultItem
	a.must("POST", "/secrets", map[string]any{"name": "ROT_KEY", "value": "ROTATE-ME-OLD-VALUE-1"}, &s)
	for i := 0; i < 3; i++ {
		syncBoth(a, b)
	}
	eventually(t, "B has the value", func() bool { syncBoth(a, b); return b.vaultValue(s.ID) == "ROTATE-ME-OLD-VALUE-1" })
	var items []vaultItem
	b.must("GET", "/secrets", nil, &items)
	if len(items) != 1 || !items[0].HasValue {
		t.Fatalf("B list: %+v", items)
	}
	a.must("PUT", "/secrets/"+s.ID, map[string]any{"value": "ROTATE-ME-NEW-VALUE-2"}, nil)
	eventually(t, "B has the rotated value", func() bool { syncBoth(a, b); return b.vaultValue(s.ID) == "ROTATE-ME-NEW-VALUE-2" })
	a.must("DELETE", "/secrets/"+s.ID, nil, nil)
	eventually(t, "B dropped it", func() bool {
		syncBoth(a, b)
		return b.count(`SELECT COUNT(*) FROM vault_secret WHERE id=?`, s.ID) == 0 && b.count(`SELECT COUNT(*) FROM vault_secret_value WHERE secret_id=?`, s.ID) == 0
	})
	if n := a.count(`SELECT COUNT(*) FROM secret_envelope WHERE kind='vault_secret' AND owner_id=?`, s.ID); n != 0 {
		syncBoth(a, b)
		if n = a.count(`SELECT COUNT(*) FROM secret_envelope WHERE kind='vault_secret' AND owner_id=?`, s.ID); n != 0 {
			t.Fatalf("envelopes of a deleted secret survived: %d", n)
		}
	}
}

// A vault secret never overrides a key the account env already sets: the account value wins in a task's env.
func TestVaultSecretDoesNotOverrideAccountEnv(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake", "env": map[string]string{"CLASH_KEY": "ACCOUNT-VALUE-aa11"}}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "clash"}, &proj)
	e.must("POST", "/secrets", map[string]any{"name": "CLASH_KEY", "value": "VAULT-VALUE-bb22", "mode": "auto"}, nil)
	e.must("POST", "/secrets", map[string]any{"name": "FREE_KEY", "value": "VAULT-FREE-cc33", "mode": "auto"}, nil)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": `tool task_start {"name":"env","command":"echo C=$CLASH_KEY F=$FREE_KEY"}`}, &ag)
	var tasks []store.Task
	eventually(t, "env task ends", func() bool {
		e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
		return len(tasks) == 1 && tasks[0].State != "running" && tasks[0].State != "queued"
	})
	var out struct{ Output string }
	e.must("GET", "/tasks/"+tasks[0].ID+"/output", nil, &out)
	if !strings.Contains(out.Output, "C=ACCOUNT-VALUE-aa11") || !strings.Contains(out.Output, "F=‹secret:FREE_KEY›") || strings.Contains(out.Output, "VAULT-VALUE") {
		t.Fatalf("task output: %q", out.Output)
	}
}

func vaultRows(e *env, name string) (n int, id string) {
	n = e.count(`SELECT COUNT(*) FROM vault_secret WHERE name=? AND project_id IS NULL`, name)
	e.m.DB.QueryRowContext(context.Background(), `SELECT COALESCE(MAX(id),'') FROM vault_secret WHERE name=? AND project_id IS NULL`, name).Scan(&id)
	return
}

// A and B create the same name while unpaired, then pair: one row on both, the LWW winner's value on both, and sync
// keeps applying other ops.
func TestVaultConcurrentCreateConverges(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	var sa, sb vaultItem
	a.must("POST", "/secrets", map[string]any{"name": "FOO", "value": "VALUE-FROM-A-1111"}, &sa)
	time.Sleep(5 * time.Millisecond)
	b.must("POST", "/secrets", map[string]any{"name": "FOO", "value": "VALUE-FROM-B-2222"}, &sb)
	if sa.ID != sb.ID {
		t.Fatalf("ids differ: %s %s", sa.ID, sb.ID)
	}
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "after-pair"}, &p) // must still sync afterwards
	pairLate(a, b)
	for i := 0; i < 4; i++ {
		syncBoth(a, b)
	}
	eventually(t, "converged", func() bool {
		syncBoth(a, b)
		na, _ := vaultRows(a, "FOO")
		nb, _ := vaultRows(b, "FOO")
		va, vb := a.vaultValue(sa.ID), b.vaultValue(sa.ID)
		return na == 1 && nb == 1 && va != "" && va == vb && b.count(`SELECT COUNT(*) FROM project WHERE id=?`, p.ID) == 1
	})
	if v := a.vaultValue(sa.ID); v != "VALUE-FROM-B-2222" { // B wrote last: its envelope version is higher
		t.Errorf("winner: %q", v)
	}
	var ra, rb struct{ D string }
	a.m.DB.QueryRowContext(context.Background(), `SELECT description FROM vault_secret WHERE id=?`, sa.ID).Scan(&ra.D)
	b.m.DB.QueryRowContext(context.Background(), `SELECT description FROM vault_secret WHERE id=?`, sa.ID).Scan(&rb.D)
	if ra != rb {
		t.Errorf("rows differ: %+v %+v", ra, rb)
	}
}

// Delete on A, re-create of the same name on B (or on A itself): the secret comes back everywhere.
func TestVaultDeleteThenRecreateAcrossNodes(t *testing.T) {
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var s vaultItem
	a.must("POST", "/secrets", map[string]any{"name": "BAR", "value": "BAR-VALUE-ONE-1111"}, &s)
	eventually(t, "B has it", func() bool { syncBoth(a, b); return b.vaultValue(s.ID) == "BAR-VALUE-ONE-1111" })
	a.must("DELETE", "/secrets/"+s.ID, nil, nil)
	eventually(t, "B dropped it", func() bool { syncBoth(a, b); return b.count(`SELECT COUNT(*) FROM vault_secret WHERE id=?`, s.ID) == 0 })
	// B re-creates it
	var s2 vaultItem
	time.Sleep(5 * time.Millisecond)
	b.must("POST", "/secrets", map[string]any{"name": "BAR", "value": "BAR-VALUE-TWO-2222"}, &s2)
	if s2.ID != s.ID {
		t.Fatalf("re-create id %s != %s", s2.ID, s.ID)
	}
	eventually(t, "A has the re-created secret", func() bool {
		syncBoth(a, b)
		return a.count(`SELECT COUNT(*) FROM vault_secret WHERE id=?`, s.ID) == 1 && a.vaultValue(s.ID) == "BAR-VALUE-TWO-2222" && b.vaultValue(s.ID) == "BAR-VALUE-TWO-2222"
	})
	// and the other way round: A deletes again and re-creates itself
	a.must("DELETE", "/secrets/"+s.ID, nil, nil)
	time.Sleep(5 * time.Millisecond)
	a.must("POST", "/secrets", map[string]any{"name": "BAR", "value": "BAR-VALUE-THREE-3333"}, nil)
	eventually(t, "B has the third value", func() bool {
		syncBoth(a, b)
		return b.count(`SELECT COUNT(*) FROM vault_secret WHERE id=?`, s.ID) == 1 && b.vaultValue(s.ID) == "BAR-VALUE-THREE-3333"
	})
}

// What a cat echoes into a purr, a canvas item or a note never carries a vault value: not in the database, not in
// the memory repo, not in any /mesh/ response; the marker is stored instead.
func TestVaultValueRedactedInMCPToolArguments(t *testing.T) {
	const val = "ECHOED-VAULT-VALUE-9f8e7d6c"
	rec := recordMesh(t)
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "echo"}, &proj)
	a.must("POST", "/secrets", map[string]any{"name": "ECHO_KEY", "value": val}, nil)
	var ag store.Agent
	a.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "wait"}, &ag)
	eventually(t, "cat idle first", func() bool {
		var x store.Agent
		a.must("GET", "/agents/"+ag.ID, nil, &x)
		return x.Status == "idle"
	})
	a.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool post_purr {"title":"T","markdown":"key is ` + val + `"}` + "\n" +
		`tool canvas_add {"type":"note","data":{"title":"n","text":"key ` + val + `"}}` + "\n" +
		`tool log_note {"text":"note with ` + val + `"}`}, nil)
	eventually(t, "cat did the calls", func() bool {
		var x store.Agent
		a.must("GET", "/agents/"+ag.ID, nil, &x)
		return x.Status == "idle" && a.count(`SELECT COUNT(*) FROM canvas_item`) == 1
	})
	if n := a.count(`SELECT COUNT(*) FROM feed_item WHERE body LIKE '%‹secret:ECHO_KEY›%'`); n != 1 {
		t.Errorf("purr marker: %d", n)
	}
	if n := a.count(`SELECT COUNT(*) FROM canvas_item WHERE data LIKE '%‹secret:ECHO_KEY›%'`); n != 1 {
		t.Errorf("canvas marker: %d", n)
	}
	for i := 0; i < 3; i++ {
		syncBoth(a, b)
	}
	eventually(t, "canvas item on B", func() bool {
		syncBoth(a, b)
		return b.count(`SELECT COUNT(*) FROM canvas_item WHERE data LIKE '%‹secret:ECHO_KEY›%'`) == 1
	})
	for _, n := range ns {
		if hits := n.dbHasText(val); len(hits) != 0 {
			t.Errorf("value in the database of a node: %v", hits)
		}
		filepath.WalkDir(n.m.Cfg.DataDir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && !strings.HasSuffix(p, ".db") && !strings.Contains(p, "-wal") && !strings.Contains(p, "-shm") && !strings.HasSuffix(p, "node.key") {
				if bs, _ := os.ReadFile(p); strings.Contains(string(bs), val) {
					t.Errorf("value in file %s", p)
				}
			}
			return nil
		})
	}
	for route, bs := range rec.snapshot() {
		for _, body := range bs {
			if strings.Contains(body, val) {
				t.Errorf("value in a response of %s", route)
			}
		}
	}
}
