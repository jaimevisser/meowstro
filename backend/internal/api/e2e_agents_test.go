package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestProjectlessAgentSwitchesProjects(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var p1, p2 store.Project
	e.must("POST", "/projects", map[string]any{"name": "one"}, &p1)
	e.must("POST", "/projects", map[string]any{"name": "two"}, &p2)

	var sug struct{ Name string }
	e.must("GET", "/agents/suggest-name", nil, &sug)
	if sug.Name == "" {
		t.Fatal("no suggested name")
	}

	// no project, explicit model
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "account_id": acc.ID, "name": sug.Name, "model": "opus"}, &ag)
	if ag.ProjectID != "" || ag.WorktreePath != "" || !strings.Contains(string(ag.Settings), `"model":"opus"`) {
		t.Fatalf("agent %+v settings %s", ag, ag.Settings)
	}

	e.must("PATCH", "/agents/"+ag.ID, map[string]any{"settings": map[string]any{"effort": "high", "context_size": "1m"}}, &ag)
	if st := string(ag.Settings); !strings.Contains(st, `"model":"opus"`) || !strings.Contains(st, `"effort":"high"`) || !strings.Contains(st, `"cwd":"scratch"`) {
		t.Fatalf("settings not merged: %s", st)
	}
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": p1.ID}, &ag)
	if ag.ProjectID != p1.ID || ag.WorktreePath == "" || ag.Branch == "" {
		t.Fatalf("attach p1: %+v", ag)
	}
	first := ag.WorktreePath
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": p2.ID}, &ag)
	if ag.ProjectID != p2.ID || ag.WorktreePath == "" || ag.WorktreePath == first {
		t.Fatalf("attach p2: %+v", ag)
	}
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": ""}, &ag)
	if ag.ProjectID != "" || ag.WorktreePath != "" {
		t.Fatalf("detach: %+v", ag)
	}

	// project-bound agents cannot switch
	var bound store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": p1.ID, "account_id": acc.ID}, &bound)
	if code := e.do("POST", "/agents/"+bound.ID+"/project", map[string]any{"project_id": p2.ID}, nil); code != 400 {
		t.Fatalf("bound agent switch: got %d", code)
	}
}

func TestEditAgentProjects(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var a, b, c store.Project
	e.must("POST", "/projects", map[string]any{"name": "a"}, &a)
	e.must("POST", "/projects", map[string]any{"name": "b"}, &b)
	e.must("POST", "/projects", map[string]any{"name": "c"}, &c)

	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{a.ID}, "account_id": acc.ID}, &pv)
	set := func(id string, ids []string) (int, store.Agent) {
		var out store.Agent
		code := e.do("PATCH", "/agents/"+id, map[string]any{"project_ids": ids}, &out)
		return code, out
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		m := map[string]bool{}
		for _, g := range got {
			m[g] = true
		}
		for _, w := range want {
			if !m[w] {
				return false
			}
		}
		return true
	}

	// a Purrvisor's access list is freely editable, including empty; duplicates collapse
	if code, got := set(pv.ID, []string{a.ID, b.ID, c.ID, b.ID}); code != 200 || !same(got.ProjectIDs, a.ID, b.ID, c.ID) {
		t.Fatalf("grow: %d %+v", code, got.ProjectIDs)
	}
	if code, got := set(pv.ID, []string{c.ID}); code != 200 || !same(got.ProjectIDs, c.ID) {
		t.Fatalf("replace: %d %+v", code, got.ProjectIDs)
	}
	e.must("GET", "/agents/"+pv.ID, nil, &pv)
	if !same(pv.ProjectIDs, c.ID) {
		t.Fatalf("not persisted: %+v", pv.ProjectIDs)
	}
	// an unknown project is a 400 and changes nothing
	if code, _ := set(pv.ID, []string{a.ID, "01NOSUCHPROJECT"}); code != 400 {
		t.Fatalf("unknown project: %d", code)
	}
	e.must("GET", "/agents/"+pv.ID, nil, &pv)
	if !same(pv.ProjectIDs, c.ID) {
		t.Fatalf("a rejected edit changed the set: %+v", pv.ProjectIDs)
	}
	if code, _ := set(pv.ID, []string{}); code != 400 {
		t.Fatalf("a Purrvisor must keep a project: %d", code)
	}
	// omitting project_ids leaves the set alone
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"name": "Whiskers 2"}, &pv)
	if pv.Name != "Whiskers 2" {
		t.Fatalf("rename %+v", pv)
	}

	// a kitten keeps the project it works in
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Kit", "project_id": a.ID, "account_id": acc.ID}, &kit)
	if code, _ := set(kit.ID, []string{b.ID}); code != 400 {
		t.Fatalf("removing the worktree project: %d", code)
	}
	if code, got := set(kit.ID, []string{a.ID, b.ID}); code != 200 || !same(got.ProjectIDs, a.ID, b.ID) || got.ProjectID != a.ID {
		t.Fatalf("kitten extra project: %d %+v", code, got)
	}
	if code, _ := set("01NOSUCHAGENT", []string{a.ID}); code != 404 {
		t.Fatalf("unknown agent: %d", code)
	}
}

// message_agent runs a known slash command in the child (/new starts a new session); an unknown "/x" stays a message.
func TestMessageAgentRunsSlashCommands(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kid.ID, nil, &a)
		return a.Status == "idle"
	})

	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"/new"}`}, nil)
	eventually(t, "new session started", func() bool { return strings.Contains(e.transcript(kid.ID), "Started a new session.") })

	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"/nosuch hello"}`}, nil)
	eventually(t, "unknown slash stays a message", func() bool {
		return strings.Contains(e.transcript(kid.ID), "Message from Whiskers: /nosuch hello")
	})
}

func TestCancelAlwaysLeavesWorking(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Stuck", "account_id": acc.ID}, &ag)
	status := func() store.Agent { var a store.Agent; e.must("GET", "/agents/"+ag.ID, nil, &a); return a }

	// "working" with no turn behind it (what a restart or a lost process leaves): cancel resets it, and is idempotent
	e.m.DB.SetAgentStatus(context.Background(), ag.ID, "working", "")
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if a := status(); a.Status != "idle" || a.StatusText != "cancelled" {
		t.Fatalf("after cancel: %+v", a)
	}
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if status().Status != "idle" {
		t.Fatal("second cancel changed the status")
	}
	var msgs []store.Message
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &msgs)
	n := 0
	for _, m := range msgs {
		if strings.Contains(string(m.Content), "Turn cancelled.") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one cancel note, got %d", n)
	}

	// a real running turn is interrupted and its queue dropped
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "sleep 20000"}, nil)
	eventually(t, "working", func() bool { return status().Status == "working" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say queued"}, nil)
	start := time.Now()
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if a := status(); a.Status != "idle" || time.Since(start) > 3*time.Second {
		t.Fatalf("after cancelling a turn: %+v (%v)", a, time.Since(start))
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(e.transcript(ag.ID), "assistant: [{\"text\":\"queued\"") || status().Status != "idle" {
		t.Fatal("queued prompt ran after cancel")
	}
}

func TestSwitchAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mkAcc := func(provider, label string) store.Account {
		var a store.Account
		body := map[string]any{"provider": provider, "label": label}
		if provider == "claude" {
			body["token"] = "x" // a token makes the account ready without a login
		}
		e.must("POST", "/accounts", body, &a)
		return a
	}
	accA, accB := mkAcc("fake", "Acc A"), mkAcc("fake", "Acc B")
	claudeAcc := mkAcc("claude", "Claude C")
	var cat struct {
		ID           string `json:"id"`
		AccountID    string `json:"account_id"`
		AccountLabel string `json:"account_label"`
		WorktreePath string `json:"worktree_path"`
		Settings     map[string]any
	}
	e.must("POST", "/agents", map[string]any{"name": "Switchy", "account_id": accA.ID}, &cat)
	var eb struct {
		Error struct{ Code, Message string }
	}
	sessions := func() int {
		var n int
		e.m.DB.QueryRow(`SELECT COUNT(*) FROM session WHERE agent_id=?`, cat.ID).Scan(&n)
		return n
	}

	// some history, then 400s and the no-op change nothing
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "remember the number 42"}, nil)
	eventually(t, "first answer", func() bool { return strings.Contains(e.transcript(cat.ID), "You said: remember the number 42") })
	e.waitSettled(cat.ID) // a working cat is not switched: the turn must be over
	e.must("GET", "/agents/"+cat.ID, nil, &cat)
	before := sessions()
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": "nope"}, &eb); code != 400 {
		t.Fatalf("unknown account: %d", code)
	}
	orphan, _ := e.m.DB.CreateAccount(context.Background(), store.Account{Provider: "fake", Protocol: "fake", Label: "Elsewhere"})
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": orphan.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "account not available on this node") {
		t.Fatalf("account not on this node: %d %+v", code, eb)
	}
	var loggedOut store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "claude", "label": "Claude not logged in"}, &loggedOut)
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": loggedOut.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, `account "Claude not logged in" is not ready on this node`) {
		t.Fatalf("account not ready: %d %+v", code, eb)
	}
	local := mkLocalAccount(t, e)
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": local.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "not an agent harness") {
		t.Fatalf("local-llm account: %d %+v", code, eb)
	}
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accA.ID}, &cat); code != 200 || cat.AccountID != accA.ID || sessions() != before {
		t.Fatalf("same account must be a no-op: %d sessions %d->%d", code, before, sessions())
	}

	// a working cat is not switched (and not cancelled); the turn holds until release is called
	hold := func() (release func()) {
		gate := filepath.Join(t.TempDir(), "gate")
		e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "await " + gate}, nil)
		return func() {
			if err := os.WriteFile(gate, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	release := hold()
	eventually(t, "working", func() bool {
		e.must("GET", "/agents/"+cat.ID, nil, &cat)
		return cat.AccountID != "" && e.status(cat.ID) == "working"
	})
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accB.ID}, &eb); code != 409 || !strings.Contains(eb.Error.Message, "stop the cat first") {
		t.Fatalf("switch while working: %d %+v", code, eb)
	}
	release()
	e.waitSettled(cat.ID)
	if strings.Contains(e.transcript(cat.ID), "Turn cancelled") {
		t.Fatal("the turn must not be cancelled implicitly")
	}

	// switch: account follows, new session, system note, model kept when valid for the provider
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"model": "bogus-model", "effort": "high"}}, nil)
	before = sessions()
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accB.ID}, &cat)
	if cat.AccountID != accB.ID || cat.AccountLabel == "" || cat.AccountLabel == accA.Label || sessions() != before+1 {
		t.Fatalf("switch: %+v sessions %d->%d", cat, before, sessions())
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Acc A (fake) to Acc B (fake).") || strings.Contains(tr, "Model reset") {
		t.Fatalf("system note: %s", tr)
	}
	// the first turn carries a recap, the second does not
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "what number?"}, nil)
	eventually(t, "recap turn", func() bool {
		return strings.Contains(e.transcript(cat.ID), "what number?") && strings.Count(e.transcript(cat.ID), "You said: ") >= 3
	})
	tr := e.transcript(cat.ID)
	if !strings.Contains(tr, "you were continued from another session") || !strings.Contains(tr, "user: remember the number 42") ||
		!strings.Contains(tr, "Continue from here; the user's new message follows:") {
		t.Fatalf("recap missing in the first prompt after the switch: %s", tr)
	}
	n := strings.Count(tr, "you were continued from another session")
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "and again?"}, nil)
	eventually(t, "second turn", func() bool { return strings.Contains(e.transcript(cat.ID), "You said: and again?") })
	e.waitSettled(cat.ID)
	if strings.Count(e.transcript(cat.ID), "you were continued from another session") != n {
		t.Fatal("the recap must only be sent on the first turn after the switch")
	}

	// a model the new provider does not offer is reset, and the note says so
	cat.Settings = nil // decoding into a non-nil map would merge with the old keys
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": claudeAcc.ID}, &cat)
	if cat.AccountID != claudeAcc.ID || cat.Settings["model"] != nil || cat.Settings["effort"] != nil {
		t.Fatalf("model must be reset: %+v", cat)
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Acc B (fake) to Claude C (claude). Model reset to default.") {
		t.Fatalf("note: %s", tr)
	}

	// a full Claude model id survives a switch to a Claude account
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accA.ID}, nil)
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"model": "claude-sonnet-4-5"}}, nil)
	cat.Settings = nil
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": claudeAcc.ID}, &cat)
	if cat.Settings["model"] != "claude-sonnet-4-5" {
		t.Fatalf("full claude model id must be kept: %+v", cat.Settings)
	}

	// the /account slash command goes through the same switch: note, new session, recap, working check
	if code := e.do("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account Nobody"}, &eb); code != 400 || !strings.Contains(eb.Error.Message, `unknown account "Nobody"`) {
		t.Fatalf("/account unknown: %d %+v", code, eb)
	}
	before = sessions()
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account " + accB.Label}, nil)
	if sessions() != before+1 || e.accountOf(cat.ID) != accB.ID {
		t.Fatalf("/account did not switch: sessions %d->%d", before, sessions())
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Claude C (claude) to Acc B (fake).") || !strings.Contains(tr, "Switched to Acc B (new session).") {
		t.Fatalf("/account note: %s", tr)
	}
	n = strings.Count(e.transcript(cat.ID), "you were continued from another session")
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "after the slash switch"}, nil)
	eventually(t, "recap after /account", func() bool { return strings.Count(e.transcript(cat.ID), "you were continued from another session") > n })
	e.waitSettled(cat.ID)
	release = hold()
	eventually(t, "working again", func() bool { return e.status(cat.ID) == "working" })
	if code := e.do("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account " + accA.Label}, &eb); code != 409 || !strings.Contains(eb.Error.Message, "stop the cat first") {
		t.Fatalf("/account while working: %d %+v", code, eb)
	}
	release()
	e.waitSettled(cat.ID)
}

func (e *env) accountOf(agentID string) string {
	var a struct {
		AccountID string `json:"account_id"`
	}
	e.must("GET", "/agents/"+agentID, nil, &a)
	return a.AccountID
}

func mkLocalAccount(t *testing.T, e *env) store.Account {
	var a store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "label": "Local", "settings": map[string]any{"model": "m"}}, &a)
	return a
}

func TestTranscriptPaging(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Pager", "account_id": acc.ID}, &ag)
	for i := 1; i <= 12; i++ { // each note is one transcript message
		e.m.SystemNote(context.Background(), ag, fmt.Sprintf("note %d", i))
	}
	get := func(q string) ([]store.Message, string, int) {
		req, _ := http.NewRequest("GET", e.url+"/api/v1/agents/"+ag.ID+"/messages"+q, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var ms []store.Message
		if resp.StatusCode == 200 {
			json.NewDecoder(resp.Body).Decode(&ms)
		}
		return ms, resp.Header.Get("X-Has-More-Before"), resp.StatusCode
	}
	seqs := func(ms []store.Message) []int {
		var o []int
		for _, m := range ms {
			o = append(o, m.Seq)
		}
		return o
	}
	all, hdr, _ := get("")
	if len(all) != 12 || hdr != "" {
		t.Fatalf("no limit: %d messages, header %q", len(all), hdr)
	}
	first := all[0].Seq
	// newest limit, oldest first
	ms, hdr, _ := get("?limit=5")
	if len(ms) != 5 || ms[4].Seq != all[11].Seq || ms[0].Seq != all[7].Seq || hdr != "true" {
		t.Fatalf("newest 5: %v header %q", seqs(ms), hdr)
	}
	// walk back with before_seq to the start
	var walked []int
	cursor := ms[0].Seq
	for i := 0; i < 5; i++ {
		page, more, _ := get(fmt.Sprintf("?limit=5&before_seq=%d", cursor))
		if len(page) == 0 {
			t.Fatal("empty page while walking back")
		}
		walked = append(seqs(page), walked...)
		cursor = page[0].Seq
		if more == "false" {
			if page[0].Seq != first {
				t.Fatalf("has_more_before false before the start: %v", seqs(page))
			}
			break
		}
		if more != "true" {
			t.Fatalf("header %q", more)
		}
	}
	if len(walked) != 7 || walked[0] != first {
		t.Fatalf("walk back: %v", walked)
	}
	// the whole thing fits: header false
	if ms, hdr, _ := get("?limit=500"); len(ms) != 12 || hdr != "false" {
		t.Fatalf("limit 500: %d %q", len(ms), hdr)
	}
	// before_seq without limit and after_seq keep their meaning
	if ms, _, _ := get(fmt.Sprintf("?before_seq=%d", all[3].Seq)); len(ms) != 3 {
		t.Fatalf("before_seq only: %v", seqs(ms))
	}
	if ms, hdr, _ := get(fmt.Sprintf("?after_seq=%d", all[9].Seq)); len(ms) != 2 || hdr != "" {
		t.Fatalf("after_seq: %v %q", seqs(ms), hdr)
	}
	if ms, hdr, _ := get(fmt.Sprintf("?after_seq=%d&limit=3", all[1].Seq)); len(ms) != 3 || ms[0].Seq != all[2].Seq || hdr != "true" {
		t.Fatalf("after_seq+limit (forward page): %v %q", seqs(ms), hdr)
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?limit=x", "?before_seq=-1", "?after_seq=abc"} {
		if _, _, code := get(q); code != 400 {
			t.Fatalf("%s -> %d, want 400", q, code)
		}
	}
}

// The compacting ring (status_text "compacting") stops when the provider reports the compaction done, even while the
// turn goes on, and a queued /compact is never merged with the plain prompts around it.
func TestCompactingStatusEndsWithCompaction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "cmp"}, &proj)
	dir := t.TempDir()
	g1, g2, g3 := filepath.Join(dir, "g1"), filepath.Join(dir, "g2"), filepath.Join(dir, "g3")
	open := func(p string) {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "await " + g1}, &ag)
	text := func() (string, string) {
		var a struct {
			Status     string `json:"status"`
			StatusText string `json:"status_text"`
		}
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status, a.StatusText
	}
	e.waitOn("first turn running", func() bool { s, _ := text(); return s == "working" })
	// queued behind the busy turn: the compaction, then plain work
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact\nawait " + g2 + "\ncompacted 5000\nawait " + g3}, nil)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "bash echo follow-up"}, nil)
	open(g1)
	e.waitOn("compacting", func() bool { _, st := text(); return st == "compacting" })
	open(g2) // the provider reports the compaction done; the turn is still running (g3)
	e.waitOn("ring stops", func() bool { s, st := text(); return s == "working" && st == "" })
	if strings.Contains(e.transcript(ag.ID), "ran: echo follow-up") {
		t.Fatal("the queued message must not run inside the /compact turn")
	}
	open(g3)
	e.waitTranscript(ag.ID, "ran: echo follow-up")
	e.waitSettled(ag.ID)
}

func TestContextTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "tok"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "say hi\nusage 10 20 1000 5\nusage 4 6 2000 0"}, &ag)
	get := func() store.Agent {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a
	}
	eventually(t, "context size recorded", func() bool { return get().ContextTokens == 2004 })
	var ms []store.Message
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
	var usage []store.Message
	for _, m := range ms {
		if m.Role == "usage" {
			usage = append(usage, m)
		}
	}
	if len(usage) != 1 || !strings.Contains(string(usage[0].Content), `"context":2004`) || !strings.Contains(string(usage[0].Content), `"input":14`) ||
		!strings.Contains(string(usage[0].Content), `"model":"fake-model"`) || ms[len(ms)-1].Role != "usage" {
		t.Fatalf("usage messages %+v", usage)
	}
	if a := get(); a.TokensTotal != 10+20+1000+5+4+6+2000 {
		t.Fatalf("tokens_total %d", a.TokensTotal)
	}
	// a provider that reports nothing leaves the context size alone
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say quiet"}, nil)
	eventually(t, "quiet turn", func() bool { return strings.Contains(e.transcript(ag.ID), "quiet") && e.status(ag.ID) == "idle" })
	if a := get(); a.ContextTokens != 2004 {
		t.Fatalf("context %d", a.ContextTokens)
	}
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
	if n := strings.Count(e.transcript(ag.ID), `"usage"`); n > 1 {
		t.Fatalf("quiet turn added a usage message: %d", n)
	}
	// /compact: the provider reports the post-compact size; the ring follows without a new turn (a compact that reports
	// none keeps the old value, see store tests)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact"}, nil)
	e.waitOn("compact turn", func() bool { return strings.Contains(e.transcript(ag.ID), "/compact") && e.settled(ag.ID) })
	if a := get(); a.ContextTokens != 2004 {
		t.Fatalf("compact without a reported size must keep the context: %d", a.ContextTokens)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact\ncompacted 8988"}, nil)
	eventually(t, "post-compact size", func() bool { return get().ContextTokens == 8988 })
	// /new starts a fresh session: unknown again
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "reset", func() bool { return get().ContextTokens == 0 })
	if a := get(); a.TokensTotal != 3045 {
		t.Fatalf("tokens_total after /new %d", a.TokensTotal)
	}
}

func TestCopilotCredits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "cred"}, &proj)
	var ag store.Agent
	// cumulative 2.5 credits after the first turn
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "say one\ncredits 2500000000"}, &ag)
	get := func() store.Agent {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a
	}
	usage := func() []string {
		var ms []store.Message
		e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
		var out []string
		for _, m := range ms {
			if m.Role == "usage" {
				out = append(out, string(m.Content))
			}
		}
		return out
	}
	// the total is stored before the turn's usage message is added: wait for both
	eventually(t, "first credits", func() bool { c := get().CreditsTotal; return c != nil && *c == 2.5 && len(usage()) == 1 })
	if u := usage(); len(u) != 1 || !strings.Contains(u[0], `"credits":2.5`) {
		t.Fatalf("usage %v", u)
	}
	// a later turn reports the cumulative 3.0: this turn used 0.5
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say two\ncredits 3000000000"}, nil)
	eventually(t, "delta", func() bool { c := get().CreditsTotal; return c != nil && *c == 3.0 && len(usage()) == 2 })
	if u := usage(); len(u) != 2 || !strings.Contains(u[1], `"credits":0.5`) {
		t.Fatalf("usage %v", u)
	}
	// not complete = unknown: no credits on the turn, total unchanged
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say three\ncredits 3500000000 partial"}, nil)
	eventually(t, "partial turn", func() bool { return len(usage()) == 3 })
	if u := usage(); strings.Contains(u[2], "credits") || *get().CreditsTotal != 3.0 {
		t.Fatalf("partial must be unknown: %v", u)
	}
	// the next complete figure covers the unknown turn too
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say four\ncredits 4000000000"}, nil)
	eventually(t, "recovered", func() bool { return len(usage()) == 4 })
	if u := usage(); !strings.Contains(u[3], `"credits":1`) || *get().CreditsTotal != 4.0 {
		t.Fatalf("usage %v", u)
	}
	// Copilot's lastCallInputTokens feeds the context ring; a turn without it keeps the previous value
	if get().ContextTokens != 0 {
		t.Fatalf("context before: %d", get().ContextTokens)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say five\ncredits 4500000000 ok 24978"}, nil)
	eventually(t, "context from lastCallInputTokens", func() bool { return get().ContextTokens == 24978 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say six\ncredits 5000000000"}, nil)
	eventually(t, "sixth turn", func() bool { return len(usage()) == 6 })
	if get().ContextTokens != 24978 {
		t.Fatalf("context must stay: %d", get().ContextTokens)
	}
	// a provider that reports the model's window (Copilot: maxPromptTokens) fills context_window; /new clears it
	if get().ContextWindow != 0 {
		t.Fatalf("window before: %d", get().ContextWindow)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say seven\nusage 100 10 900 0 872000"}, nil)
	eventually(t, "context window", func() bool { a := get(); return a.ContextWindow == 872000 && a.ContextTokens == 1000 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "window reset", func() bool { a := get(); return a.ContextWindow == 0 && a.ContextTokens == 0 })
}

// New projects and cats get folders named after what the UI shows; a taken name gets -2.
func TestDataFolderNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	data := e.m.Cfg.DataDir
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "My Acct"}, &acc)
	if home, err := e.m.AccountHome(context.Background(), acc.ID); err != nil || home != filepath.Join(data, "accounts", "fake-my-acct", "home") {
		t.Fatalf("account home %q %v", home, err)
	}
	var p store.Project
	e.must("POST", "/projects", map[string]any{"name": "My App/x"}, &p)
	if !exists(filepath.Join(data, "repos", "my-appx.git")) {
		t.Fatalf("repo folder missing: %+v", p.Replicas)
	}
	var a, b, pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Mr. Mittens", "project_id": p.ID, "account_id": acc.ID}, &a)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Mr. Mittens", "project_id": p.ID, "account_id": acc.ID}, &b)
	if a.WorktreePath != filepath.Join(data, "work", "my-appx", "mr.-mittens") || b.WorktreePath != filepath.Join(data, "work", "my-appx", "mr.-mittens-2") {
		t.Fatalf("worktrees %q %q", a.WorktreePath, b.WorktreePath)
	}
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Whiskers", "account_id": acc.ID}, &pv)
	if pv.WorktreePath == "" || !exists(pv.WorktreePath) || filepath.Base(pv.WorktreePath) != "whiskers" || !strings.HasPrefix(pv.WorktreePath, filepath.Join(data, "work")) {
		t.Fatalf("purrvisor worktree missing: %q", pv.WorktreePath)
	}
	// renaming a cat does not move its folder
	e.must("PATCH", "/agents/"+a.ID, map[string]any{"name": "Other"}, nil)
	if !exists(a.WorktreePath) {
		t.Fatal("folder must stay after a rename")
	}
}

// compact_self / new_self queue the command for the calling Purrvisor to run after its turn; kittens do not have them.
func TestSelfCommands(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"tool compact_self {}\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	eventually(t, "kid answered", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && len(e.toolResults(kids[0].ID)) > 0
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	if r := e.toolResults(kids[0].ID); strings.Contains(strings.Join(r, "\n"), "queued") {
		t.Fatalf("a kitten must not have compact_self: %v", r)
	}
	eventually(t, "purrvisor idle", func() bool { return e.status(pv.ID) == "idle" })

	// a running task refuses it
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool task_start {\"command\":\"sleep 3\",\"name\":\"nap\"}\ntool new_self {}"}, nil)
	eventually(t, "refused with a task", func() bool {
		return strings.Contains(strings.Join(e.toolResults(pv.ID), "\n"), "running task")
	})
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(e.transcript(pv.ID), "Started a new session.") {
		t.Fatal("/new ran although the call was refused")
	}
	eventually(t, "task done", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+pv.ID, nil, &a)
		return a.TasksRunning == 0 && a.Status == "idle"
	})

	// called twice: one /new, after the turn that called it
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool new_self {}\ntool new_self {}\nsay turn-over"}, nil)
	eventually(t, "new session after the turn", func() bool { return strings.Contains(e.transcript(pv.ID), "Started a new session.") })
	tr := e.transcript(pv.ID)
	if strings.Index(tr, "turn-over") > strings.Index(tr, "Started a new session.") {
		t.Fatalf("the command must run after the turn:\n%s", tr)
	}
	time.Sleep(300 * time.Millisecond)
	if n := strings.Count(e.transcript(pv.ID), "Started a new session."); n != 1 {
		t.Fatalf("want one /new, got %d", n)
	}

	// compact_self queues the provider command
	before := strings.Count(e.transcript(pv.ID), "/compact")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool compact_self {}"}, nil)
	eventually(t, "compact ran", func() bool { return strings.Count(e.transcript(pv.ID), "/compact") > before+1 })
}

// list_agents answers within core.ListGitWait while one cat's git is blocked: that cat's row carries its last known
// files with git_stale, the others are fresh, and the blocked git is still running when the answer arrives. The
// 2026-12-31 899s hang was the Mac sleeping mid-call; this pins down that git alone can never hold the call.
func TestListAgentsAnswersWhileOneCatsGitIsBlocked(t *testing.T) {
	t.Parallel()
	var slowID sync.Map // "id" -> agent id whose git blocks
	release := make(chan struct{})
	blocked := make(chan struct{}, 16)
	clk := clock.NewFake(time.Now())
	e := newEnvOpts(t, envOpts{clock: clk, gitHook: func(ctx context.Context, agentID string) {
		if id, ok := slowID.Load("id"); !ok || id != agentID {
			return
		}
		blocked <- struct{}{}
		select { // like a hung git: only the refresh's own deadline (or the test) ends it
		case <-release:
		case <-ctx.Done():
		}
	}})
	t.Cleanup(func() { close(release) })
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var caller, slow, fast store.Agent
	for _, x := range []struct {
		name string
		a    *store.Agent
	}{{"Caller", &caller}, {"Slow", &slow}, {"Fast", &fast}} {
		e.must("POST", "/agents", map[string]any{"kind": "agent", "name": x.name, "project_id": proj.ID, "account_id": acc.ID}, x.a)
	}
	for _, a := range []*store.Agent{&caller, &slow, &fast} {
		id := a.ID
		e.waitOn(a.Name+" idle with a worktree", func() bool {
			e.must("GET", "/agents/"+id, nil, a)
			return a.Status == "idle" && a.WorktreePath != ""
		})
	}
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(slow.WorktreePath, "wip.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.m.InvalidateGit(slow.ID)
	if gi := e.m.GitInfo(ctx, slow); gi.Stale || gi.Changes.Files != 1 {
		t.Fatalf("slow cat's git info before blocking: %+v", gi)
	}

	slowID.Store("id", slow.ID)
	e.m.InvalidateGit(slow.ID)
	e.m.InvalidateGit(fast.ID)
	type answer struct {
		text string
		ok   bool
	}
	got := make(chan answer, 1)
	go func() { text, ok := e.mcpTool(caller.ID, "list_agents", map[string]any{}); got <- answer{text, ok} }()
	select {
	case <-blocked:
	case <-time.After(waitLimit):
		t.Fatal("the slow cat's git refresh never started")
	}
	if err := clk.WaitTimer(core.ListGitWait, waitLimit); err != nil {
		t.Fatal(err)
	}
	// join the fast cat's refresh (single flight: the one list_agents started) so its row is fresh in real time
	if gi := e.m.GitInfo(ctx, fast); gi.Stale {
		t.Fatalf("fast cat's git info: %+v", gi)
	}
	select {
	case a := <-got:
		t.Fatalf("list_agents answered before its git wait ended, so it did not wait for the slow cat: %s", a.text)
	default:
	}
	clk.Advance(core.ListGitWait)
	var a answer
	select {
	case a = <-got:
	case <-time.After(waitLimit):
		t.Fatal("list_agents still blocked after its git wait ended")
	}
	select {
	case <-release:
		t.Fatal("released too early")
	default: // the slow git is still blocked: the answer did not wait for it
	}
	if !a.ok {
		t.Fatalf("list_agents failed: %s", a.text)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(a.text), &rows); err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]any{}
	for _, r := range rows {
		byName[r["Name"].(string)] = r
	}
	if r := byName["Slow"]; r == nil || r["git_stale"] != true || r["Files"] != float64(1) {
		t.Fatalf("slow row should be stale with its last known files: %v", r)
	}
	if r := byName["Fast"]; r == nil || r["git_stale"] != nil {
		t.Fatalf("fast row should be fresh: %v", r)
	}
	if byName["Caller"] != nil {
		t.Fatalf("the caller is not listed: %s", a.text)
	}
}

// guardKitten spawns a kitten whose first turn reports a 2004-token context, with the context guard at threshold
// tokens. The first prompt's "say recalled" line comes back in a recap, so a second "recalled" proves one.
func guardKitten(t *testing.T, threshold string) (*env, store.Agent) {
	e := newEnv(t)
	if err := e.m.DB.SetSetting(context.Background(), core.ContextGuardKey, threshold); err != nil {
		t.Fatal(err)
	}
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "guard"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "go\nsay recalled\nusage 4 6 2000 0"}, &ag)
	e.waitOn("context recorded", func() bool {
		a, _ := e.m.DB.GetAgent(context.Background(), ag.ID)
		return a.ContextTokens == 2004
	})
	e.waitSettled(ag.ID)
	return e, ag
}

// assistantTexts are the assistant text messages of a cat, oldest first.
func assistantTexts(e *env, agentID string) []string {
	var ms []store.Message
	e.must("GET", "/agents/"+agentID+"/messages", nil, &ms)
	var out []string
	for _, m := range ms {
		if m.Role != "assistant" && m.Role != "system" {
			continue
		}
		var blocks []struct{ Text string }
		json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			out = append(out, m.Role+": "+b.Text)
		}
	}
	return out
}

func indexOf(list []string, prefix string) int {
	for i, s := range list {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

// A kitten over the context guard threshold compacts in a turn of its own before a plain message is delivered.
func TestContextGuardCompactsBeforeMessage(t *testing.T) {
	t.Parallel()
	e, ag := guardKitten(t, "1000")
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say after"}, nil)
	e.waitTranscript(ag.ID, "Context guard: compacted at 2k before this message.")
	e.waitTranscript(ag.ID, "after")
	e.waitSettled(ag.ID)
	msgs := assistantTexts(e, ag.ID)
	compact, note, after := indexOf(msgs, "assistant: You said: /compact"), indexOf(msgs, "system: Context guard: compacted"), indexOf(msgs, "assistant: after")
	if compact < 0 || note < compact || after < note {
		t.Fatalf("want compact turn, note, then the message: %q", msgs)
	}
	if got := msgs[compact]; got != "assistant: You said: /compact" {
		t.Fatalf("the message rode along with the /compact turn: %q", got)
	}
}

// A new assignment to a kitten over the threshold starts a new session with a recap instead of compacting.
func TestContextGuardNewSessionForAssignment(t *testing.T) {
	t.Parallel()
	e, ag := guardKitten(t, "1000")
	before, _ := e.m.DB.LatestSession(context.Background(), ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "do it\nsay job", "assignment": map[string]any{"kind": "research"}}, nil)
	e.waitTranscript(ag.ID, "Context guard: started a new session at 2k")
	e.waitSettled(ag.ID)
	msgs := assistantTexts(e, ag.ID)
	if indexOf(msgs, "assistant: You said: /compact") >= 0 {
		t.Fatalf("an assignment must not compact: %q", msgs)
	}
	n := 0
	for _, s := range msgs {
		if s == "assistant: recalled" {
			n++
		}
	}
	if n != 2 || indexOf(msgs, "assistant: job") < 0 {
		t.Fatalf("want the assignment delivered with a recap of the earlier session: %q", msgs)
	}
	after, _ := e.m.DB.LatestSession(context.Background(), ag.ID)
	if after.ID == before.ID || after.RecapPending {
		t.Fatalf("want a new session whose recap was delivered: before %+v after %+v", before, after)
	}
}

// 0 turns the guard off.
func TestContextGuardOff(t *testing.T) {
	t.Parallel()
	e, ag := guardKitten(t, "0")
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say after"}, nil)
	e.waitTranscript(ag.ID, "after")
	e.waitSettled(ag.ID)
	if tr := e.transcript(ag.ID); strings.Contains(tr, "Context guard") || strings.Contains(tr, "You said: /compact") {
		t.Fatalf("guard ran while off:\n%s", tr)
	}
}

// A Purrvisor over the threshold is never reset, but work_complete tells it to consider it.
func TestContextGuardHintsPurrvisor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := e.m.DB.SetSetting(context.Background(), core.ContextGuardKey, "1000"); err != nil {
		t.Fatal(err)
	}
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID,
		"task": "say hi\nusage 4 6 2000 0"}, &pv)
	e.waitOn("context recorded", func() bool {
		a, _ := e.m.DB.GetAgent(context.Background(), pv.ID)
		return a.ContextTokens == 2004
	})
	e.waitSettled(pv.ID)
	res, ok := e.mcpTool(pv.ID, "work_add", map[string]any{"text": "say done"})
	if !ok {
		t.Fatal(res)
	}
	var w store.WorkItem
	if err := json.Unmarshal([]byte(res), &w); err != nil || w.ID == "" {
		t.Fatalf("work_add: %v %s", err, res)
	}
	e.waitSettled(pv.ID)
	res, ok = e.mcpTool(pv.ID, "work_complete", map[string]any{"item": w.ID})
	if !ok || !strings.Contains(res, "context 2k: consider compact_self / new_self") {
		t.Fatalf("work_complete: %s", res)
	}
	e.waitSettled(pv.ID)
	if strings.Contains(e.transcript(pv.ID), "Context guard") {
		t.Fatal("a Purrvisor must not be reset by the guard")
	}
}
