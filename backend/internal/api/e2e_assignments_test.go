package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Verification is derived from bound runs: a pass counts only at the clean HEAD it ran on, for the assignment it was
// started under. Edits, a moved HEAD, a reused cat's new assignment and acknowledgement are each checked here.
func TestAssignmentVerificationBinding(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "make it pass", "kind": "code", "checks": []map[string]string{{"label": "check", "command": "echo ok"}}}}, &kid)
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		return kid.Status == "idle" && kid.WorktreePath != ""
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	hasReason := func(v core.Verification, s string) bool {
		for _, r := range v.Reasons {
			if strings.Contains(r, s) {
				return true
			}
		}
		return false
	}
	runCheck := func(command string) {
		before, _ := e.m.DB.ListTasks(ctx, kid.ID)
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"check\",\"command\":\"" + command + "\"}"}, nil)
		eventually(t, "check started and finished", func() bool {
			tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
			// a declared check runs as a heavy task, so it starts "queued": that is not finished either
			if len(tasks) != len(before)+1 {
				return false
			}
			st := tasks[len(tasks)-1].State
			return st != "running" && st != "queued"
		})
	}

	if v := verification(); v.State != "unverified" || v.Kind != "code" || !hasReason(v, "check check: missing") {
		t.Fatalf("before any run: %+v", v)
	}
	runCheck("echo ok")
	if v := verification(); v.State != "verified" || len(v.Checks) != 1 || v.Checks[0].State != "passed" || v.Revision.DirtyFiles != 0 {
		t.Fatalf("clean pass at HEAD should verify: %+v", v)
	}

	// an edit after the pass: the tree is dirty now, so the pass no longer covers it
	if err := os.WriteFile(filepath.Join(kid.WorktreePath, "edit.txt"), []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := verification(); v.State != "unverified" || !hasReason(v, "uncommitted changes") {
		t.Fatalf("edit after pass must not verify: %+v", v)
	}
	os.Remove(filepath.Join(kid.WorktreePath, "edit.txt"))

	// a commit after the pass moves HEAD: the pass is stale
	git := func(args ...string) {
		full := append([]string{"-C", kid.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@e.x"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("commit", "--allow-empty", "--no-verify", "-q", "-m", "chore: move head")
	if v := verification(); v.State != "unverified" || v.Checks[0].State != "stale" {
		t.Fatalf("HEAD moved after the pass: %+v", v)
	}
	runCheck("echo ok")
	if v := verification(); v.State != "verified" {
		t.Fatalf("a fresh pass at the new HEAD should verify: %+v", v)
	}

	// a reused cat: a new assignment closes A; A's passes are not B's proof
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second job", "assignment": map[string]any{"kind": "research"}}, nil)
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
	if len(asgs.Assignments) != 2 || asgs.Assignments[0].Goal != "second job" || asgs.Assignments[0].State != "active" || asgs.Assignments[1].State != "closed" {
		t.Fatalf("assignments after reuse: %+v", asgs.Assignments)
	}
	research := asgs.Assignments[0]
	if v := verification(); v.State != "unverified" || v.AssignmentID != research.ID || !hasReason(v, "acknowledgement") {
		t.Fatalf("research is never verified without acknowledgement: %+v", v)
	}
	closedCode := asgs.Assignments[1]
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+closedCode.ID+"/ack", map[string]string{"note": "late"}, nil); code != 400 {
		t.Fatalf("acking a closed assignment: status %d", code)
	}
	var acked store.Assignment
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+research.ID+"/ack", map[string]string{"note": "reads fine"}, &acked)
	if acked.Ack == nil || acked.Ack.By != "user" || acked.Ack.Note != "reads fine" {
		t.Fatalf("ack not recorded: %+v", acked)
	}
	if v := verification(); v.State != "reviewed" {
		t.Fatalf("acknowledged research should be reviewed: %+v", v)
	}
}

// The supervisor's tools: spawn with an assignment, message a reused kitten with a new one, and acknowledge a review.
func TestPurrvisorAssignmentTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"read the report\",\"name\":\"Kid\",\"enabled_toys\":[],\"assignment\":{\"kind\":\"research\"}}\n" +
			"tool ack_assignment {\"agent\":\"Kid\",\"note\":\"fine\"}\n" +
			"tool message_agent {\"agent\":\"Kid\",\"text\":\"second read\",\"assignment\":{\"kind\":\"review\",\"goal\":\"review B\"}}\n" +
			"tool message_agent {\"agent\":\"Kid\",\"text\":\"x\",\"kind\":\"note\",\"assignment\":{\"kind\":\"code\"}}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	eventually(t, "two assignments, the first acknowledged by the Purrvisor", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
		return len(asgs.Assignments) == 2 && asgs.Assignments[1].Ack != nil
	})
	if a := asgs.Assignments[1]; a.Ack.By != "Whiskers" || a.Ack.Note != "fine" || a.State != "closed" || a.Kind != "research" {
		t.Fatalf("first assignment after ack: %+v", a)
	}
	if a := asgs.Assignments[0]; a.Goal != "review B" || a.Kind != "review" || a.State != "active" {
		t.Fatalf("reused kitten's assignment: %+v", a)
	}
	eventually(t, "kind note with an assignment is refused", func() bool {
		return strings.Contains(e.transcript(pv.ID), "an assignment needs kind prompt")
	})
}

// report_done records the cat's summary on its assignment (reported, never verification), and list_agents shows
// each row's verification only when the cat has an active assignment.
func TestAssignmentReportAndListSummary(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid, peer, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "make it pass", "kind": "code", "checks": []map[string]string{{"label": "check", "command": "echo ok"}}}}, &kid)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Peer", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &peer)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Other", "project_id": proj.ID, "account_id": acc.ID}, &other) // no task, no assignment
	eventually(t, "both idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		e.must("GET", "/agents/"+peer.ID, nil, &peer)
		e.must("GET", "/agents/"+other.ID, nil, &other)
		return kid.Status == "idle" && peer.Status == "idle" && other.Status == "idle" && kid.WorktreePath != ""
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	if v := verification(); v.Reported != nil {
		t.Fatalf("nothing reported yet: %+v", v)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"check\",\"command\":\"echo ok\"}"}, nil)
	eventually(t, "check finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all done"}`}, nil)
	eventually(t, "report recorded", func() bool { return verification().Reported != nil })
	v := verification()
	if v.Reported.Summary != "all done" || v.Reported.AssignmentID != v.AssignmentID || v.State != "verified" {
		t.Fatalf("report should sit beside the verification: %+v", v)
	}
	wantHead := ""
	if v.Revision.DirtyFiles == 0 {
		wantHead = v.Revision.Head
	}
	if v.Reported.Head != wantHead {
		t.Fatalf("reported head %q, want %q (clean tree only)", v.Reported.Head, wantHead)
	}

	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_agents", "arguments": map[string]any{}}})
	resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(peer.ID), "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Result.Content) != 1 {
		t.Fatalf("list_agents over MCP: %v %+v", err, out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &rows); err != nil {
		t.Fatal(err)
	}
	var kidRow, otherRow map[string]any
	for _, r := range rows {
		switch r["Name"] {
		case "Kid":
			kidRow = r
		case "Other":
			otherRow = r
		}
	}
	if kidRow == nil || otherRow == nil {
		t.Fatalf("rows: %s", out.Result.Content[0].Text)
	}
	if kidRow["verification"] != "verified" || kidRow["verification_reason"] != nil {
		t.Fatalf("kid row should carry state only when verified: %v", kidRow)
	}
	if _, ok := otherRow["verification"]; ok {
		t.Fatalf("a cat without an assignment gets no verification field: %v", otherRow)
	}
}

// transcriptHas reports whether one transcript row contains all parts (a row is one line: its content is JSON).
func (e *env) transcriptHas(agentID string, parts ...string) bool {
	for _, l := range strings.Split(e.transcript(agentID), "\n") {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(l, p)
		}
		if ok {
			return true
		}
	}
	return false
}

// provider.Fake echoes the prompt it was given ("You said: ..."), so these assert what the provider received.
func TestStructuredBriefReachesProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "add retries",
		"assignment": map[string]any{"goal": "add retries", "scope": "backend/internal/http", "acceptance": "retries 3 times",
			"checks": []map[string]string{{"label": "unit", "command": "go test ./internal/http"}}}}, &kid)
	eventually(t, "brief echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #1 (code): add retries") })
	for _, want := range []string{"Scope: backend/internal/http", "Acceptance: retries 3 times", "Required checks (run each in ", "- unit: go test ./internal/http",
		"Commit your work before starting the checks", "clean tree whose HEAD is the one you report", "ask your supervisor with ask_user"} {
		if !e.transcriptHas(kid.ID, "You said: ", want) {
			t.Fatalf("provider was not sent %q:\n%s", want, e.transcript(kid.ID))
		}
	}
}

// A research assignment is never auto-verified, and the kitten is told so.
func TestResearchBriefSaysAckOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "look into it",
		"assignment": map[string]any{"goal": "survey the options", "kind": "research"}}, &kid)
	eventually(t, "brief with goal and message", func() bool {
		return e.transcriptHas(kid.ID, "You said: Assignment #1 (research): survey the options", "Message:", "look into it", "never verified automatically", "supervisor's acknowledgement")
	})
}

// Plain work reaches the provider as its text alone: no brief, and the goal is not repeated.
func TestPlainTaskIsSentAsText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "fix the bug"}, &kid)
	eventually(t, "task echoed", func() bool { return e.transcriptHas(kid.ID, "You said: fix the bug") })
	if tr := e.transcript(kid.ID); strings.Contains(tr, "Assignment #") {
		t.Fatalf("a plain task got a brief:\n%s", tr)
	}
}

// A reused kitten gets the new brief; a fresh session (/new) gets the active brief again on its first turn; later
// plain turns in the same session do not repeat it.
func TestReusedKittenAndFreshSessionGetBrief(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "first"}, &kid)
	eventually(t, "first echoed", func() bool { return e.transcriptHas(kid.ID, "You said: first") })

	checks := []map[string]string{{"label": "build", "command": "go build ./..."}}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second", "assignment": map[string]any{"goal": "second", "checks": checks}}, nil)
	eventually(t, "second brief echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #2 (code): second") })
	if !e.transcriptHas(kid.ID, "You said: ", "- build: go build ./...") {
		t.Fatalf("reused kitten was not sent its checks:\n%s", e.transcript(kid.ID))
	}

	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "idle after /new", func() bool { return e.status(kid.ID) == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "after new please"}, nil)
	eventually(t, "fresh session echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #2", "after new please") })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "same session please"}, nil)
	eventually(t, "same session echoed", func() bool { return e.transcriptHas(kid.ID, "You said: same session please") })
	if e.transcriptHas(kid.ID, "You said: ", "same session please", "Required checks (run each in") {
		t.Fatalf("a plain turn in the same session repeated the brief:\n%s", e.transcript(kid.ID))
	}
}

// A bad assignment is a 400 before anything is created: no kitten, no worktree.
func TestBadAssignmentCreatesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var eb struct{ Error struct{ Message string } }
	code := e.do("POST", "/agents", map[string]any{"kind": "agent", "name": "Orphan", "project_id": proj.ID, "account_id": acc.ID, "task": "do it",
		"assignment": map[string]any{"goal": "g", "checks": []map[string]string{{"label": "x", "command": " "}}}}, &eb)
	if code != 400 || !strings.Contains(eb.Error.Message, "check 1 has no command") {
		t.Fatalf("spawn: %d %q", code, eb.Error.Message)
	}
	var agents []store.Agent
	e.must("GET", "/agents", nil, &agents)
	for _, a := range agents {
		if a.Name == "Orphan" {
			t.Fatal("a refused spawn left an agent behind")
		}
	}
}

// A superseded assignment keeps its own report and verdict over REST: GET /verification?assignment= and the
// assignment list both show what A's report said, never B's state.
func TestSupersededAssignmentVerificationOverREST(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "A", "checks": []map[string]string{{"label": "x", "command": "echo ok"}}}}, &kid)
	eventually(t, "kid idle", func() bool { return e.status(kid.ID) == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"did A"}`}, nil)
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	eventually(t, "A reported", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
		return len(asgs.Assignments) == 1 && asgs.Assignments[0].Report != nil
	})
	a := asgs.Assignments[0]
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second", "assignment": map[string]any{"goal": "B"}}, nil)
	var v core.Verification
	eventually(t, "B active", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v.AssignmentID != "" && v.AssignmentID != a.ID
	})
	e.must("GET", "/agents/"+kid.ID+"/verification?assignment="+a.ID, nil, &v)
	if v.AssignmentID != a.ID || !v.Superseded || v.Reported == nil || v.Reported.Summary != "did A" || v.State != "unverified" {
		t.Fatalf("superseded A over REST: %+v", v)
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
	for _, x := range asgs.Assignments {
		if x.ID == a.ID && (x.State != "closed" || x.Report == nil || x.Report.Summary != "did A" || x.ReportedSummary != "did A" || x.ReportedAt == 0) {
			t.Fatalf("A in the list: %+v", x)
		}
	}
	if code := e.do("GET", "/agents/"+kid.ID+"/verification?assignment=nope", nil, nil); code != 404 {
		t.Fatalf("unknown assignment: %d, want 404", code)
	}
}

// Three reports in a row that leave a code assignment unverified escalate it: the verification says so and the
// supervising Purrvisor gets one flag message, not one per further report.
func TestEscalationMessageOnce(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"fix it\",\"name\":\"Kid\",\"enabled_toys\":[],\"assignment\":{\"kind\":\"code\",\"checks\":[{\"command\":\"echo ok\"}]}}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle with its assignment", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		_, err := e.m.DB.ActiveAssignment(ctx, kid.ID)
		return kid.Status == "idle" && err == nil
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	flags := func() int {
		list, err := e.m.DB.ListCatMessages(ctx, pv.ID, kid.ID, "flag", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	report := func(n int) {
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool report_done {\"summary\":\"done\"}"}, nil)
		defer func() {
			if t.Failed() {
				t.Log(e.transcript(kid.ID))
			}
		}()
		eventually(t, "report recorded", func() bool {
			asg, err := e.m.DB.ActiveAssignment(ctx, kid.ID)
			return err == nil && asg.SendBacks == n
		})
	}
	report(1)
	report(2)
	if v := verification(); v.Escalate || flags() != 0 {
		t.Fatalf("two unverified reports must not escalate: %+v, flags %d", v, flags())
	}
	report(3)
	if v := verification(); !v.Escalate || !strings.Contains(v.EscalateReason, "3 reports in a row without passing checks") {
		t.Fatalf("three unverified reports escalate: %+v", v)
	}
	report(4)
	if n := flags(); n != 1 {
		t.Fatalf("escalation messages: %d, want exactly 1", n)
	}
	list, _ := e.m.DB.ListCatMessages(ctx, pv.ID, kid.ID, "flag", "", 10)
	if !strings.Contains(list[0].Text, "re-scope") || !strings.Contains(list[0].Text, "ask_user") {
		t.Fatalf("escalation text: %q", list[0].Text)
	}
}

// spawn_agent and message_agent assignments carry scope into the brief the provider receives.
func TestMCPAssignmentScopeReachesProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool spawn_agent {"project":"p1","task":"do it","name":"Kid","enabled_toys":[],"assignment":{"goal":"first goal","scope":" only backend/a "}}`}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1
	})
	eventually(t, "spawn brief has scope", func() bool {
		return e.transcriptHas(kids[0].ID, "You said: Assignment #1 (code): first goal", `Scope: only backend/a\n`)
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"next","assignment":{"goal":"second goal","scope":"only backend/b"}}`}, nil)
	eventually(t, "reassignment brief has scope", func() bool {
		return e.transcriptHas(kids[0].ID, "You said: Assignment #2 (code): second goal", "Scope: only backend/b")
	})
}

// General delegation (G1): a proposal with a supervisor_review requirement completes only on the Purrvisor's explicit,
// current review; stale decisions and invalid specs are refused, and a refused spawn creates no agent.
func TestGeneralDelegationReviewFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"bad","name":"Bad","enabled_toys":[],"assignment":{"goal":"g","requirements":[{"id":"x","type":"telepathy"}]}}` + "\n" +
			`tool spawn_agent {"project":"p1","task":"write the proposal","name":"Kid","enabled_toys":[],"assignment":{"kind":"general","goal":"proposal","constraints":"max 2 pages","deliverables":["proposal.md"],"requirements":[{"id":"rev","type":"supervisor_review","label":"Sign-off"}]}}`}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned, bad spec refused", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && strings.Contains(e.transcript(pv.ID), "unknown type")
	})
	kid := kids[0]
	if kid.Name != "Kid" {
		t.Fatalf("only the valid spawn may exist: %+v", kids)
	}
	eventually(t, "brief delivered with requirements", func() bool {
		return e.transcriptHas(kid.ID, "You said: Assignment #1 (general): proposal", "Constraints: max 2 pages", "- proposal.md", "rev [supervisor_review] Sign-off")
	})
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	v := verification()
	if v.Completion.State != "incomplete" || v.State != "unverified" || v.Completion.Path != "review" {
		t.Fatalf("before any submission: %+v", v)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"proposal ready"}`}, nil)
	eventually(t, "submission counted", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "report names the pending review", func() bool {
		return strings.Contains(e.transcript(pv.ID), "Pending: Sign-off [supervisor_review id=rev]")
	})
	// a review that names the wrong submission is refused, over REST too
	var errOut map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+v.AssignmentID+"/review", map[string]any{"submission": 7, "requirement": "rev", "decision": "approve"}, &errOut); code != 400 {
		t.Fatalf("stale review status %d: %v", code, errOut)
	}
	if verification().Completion.State != "incomplete" {
		t.Fatal("a refused review must change nothing")
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_agents", "arguments": map[string]any{}}})
	resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(pv.ID), "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), `\"pending_requirements\":[{\"id\":\"rev\",\"type\":\"supervisor_review\",\"state\":\"pending\"}]`) {
		t.Fatalf("list_agents lacks the pending requirement ids: %s", raw)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool review_assignment {"agent":"Kid","assignment":%q,"submission":1,"requirement":"rev","decision":"approve"}`, v.AssignmentID)}, nil)
	eventually(t, "approved by the Purrvisor", func() bool {
		v := verification()
		return v.Completion.State == "satisfied" && v.State == "reviewed" && len(v.Completion.Requirements) == 1 && v.Completion.Requirements[0].By == "Whiskers"
	})
}

// G2: evidence is a claim on report_done; a peer review is decided over MCP only by its named reviewer (never the
// assignee, never a Purrvisor); a human sign-off is the user's over REST and grants nothing the cat did not have.
func TestGeneralDelegationG2Flow(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"check the invoice","name":"Rev","enabled_toys":[]}`}, &pv)
	agentNamed := func(name string) (store.Agent, bool) {
		var all []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &all)
		for _, a := range all {
			if a.Name == name {
				return a, true
			}
		}
		return store.Agent{}, false
	}
	var rev store.Agent
	eventually(t, "reviewer spawned", func() bool {
		var ok bool
		rev, ok = agentNamed("Rev")
		return ok
	})
	spec := func(reviewer string) string {
		return `tool spawn_agent {"project":"p1","task":"invoice","name":"Asg","enabled_toys":[],"assignment":{"kind":"general","goal":"invoice","requirements":[` +
			`{"id":"ev","type":"evidence"},{"id":"pr","type":"peer_review","params":{"reviewer":"` + reviewer + `"}},{"id":"sign","type":"human_signoff","label":"Client sign-off"}]}}`
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": spec("Nobody")}, nil)
	eventually(t, "unknown reviewer refused, nothing spawned", func() bool {
		return strings.Contains(e.transcript(pv.ID), "not a cat in this project")
	})
	if _, ok := agentNamed("Asg"); ok {
		t.Fatal("a refused spawn must create nothing")
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": spec("Rev")}, nil)
	var kid store.Agent
	eventually(t, "assignee spawned with requirements", func() bool {
		var ok bool
		kid, ok = agentNamed("Asg")
		return ok
	})
	eventually(t, "brief names every requirement", func() bool {
		return e.transcriptHas(kid.ID, "ev [evidence]", "pr [peer_review] Peer review by Rev", "sign [human_signoff] Client sign-off")
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	aid := verification().AssignmentID
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"invoice ready","evidence":[{"kind":"file","ref":"invoice.pdf"}]}`}, nil)
	eventually(t, "submission counted", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "reviewer asked to decide", func() bool {
		return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment", aid)
	})
	eventually(t, "evidence labelled as a claim", func() bool {
		return e.transcriptHas(pv.ID, "Claimed by the cat, not verified: file invoice.pdf")
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":1,"requirement":"pr","decision":"approve"}`, aid)}, nil)
	eventually(t, "the assignee cannot review itself", func() bool {
		return e.transcriptHas(kid.ID, "an agent cannot review its own work")
	})
	e.must("POST", "/agents/"+rev.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":1,"requirement":"pr","decision":"approve"}`, aid)}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool review_assignment {"agent":"Asg","assignment":%q,"submission":1,"requirement":"sign","decision":"approve"}`, aid)}, nil)
	eventually(t, "a Purrvisor cannot give a human sign-off", func() bool {
		return e.transcriptHas(pv.ID, "decided by the user, with the sign-off endpoint")
	})
	var errOut map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/review", map[string]any{"submission": 1, "requirement": "pr", "decision": "approve"}, &errOut); code != 400 {
		t.Fatalf("REST must not decide a peer review: %d %v", code, errOut)
	}
	eventually(t, "reviewer approved over MCP", func() bool {
		for _, r := range verification().Completion.Requirements {
			if r.ID == "pr" && r.State == "satisfied" {
				return true
			}
		}
		return false
	})
	if v := verification(); v.Completion.State != "incomplete" || v.State != "unverified" {
		t.Fatalf("the sign-off is still pending: %+v", v)
	}
	var errSign map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/review", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &errSign); code != 400 {
		t.Fatalf("the supervisor-review route must not decide a sign-off: %d %v", code, errSign)
	}
	var signed store.AssignmentReview
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &signed)
	if signed.By != "user" || signed.ByID != "" {
		t.Fatalf("sign-off: %+v", signed)
	}
	if v := verification(); v.Completion.State != "satisfied" || v.State != "reviewed" {
		t.Fatalf("after sign-off: %+v", v)
	}
	var list struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &list)
	var peer store.AssignmentReview
	for _, rv := range list.Assignments[0].Reviews {
		if rv.RequirementID == "pr" {
			peer = rv
		}
	}
	if peer.ByID != rev.ID || peer.By != "Rev" {
		t.Fatalf("peer review must carry the reviewer's identity: %+v", peer)
	}
}

// Integration: evidence, a peer review and a human sign-off on one assignment. A return from one requirement closes the
// whole submission; a resubmission makes earlier decisions stale; only the new submission's decisions complete it.
func TestGeneralDelegationMixedRequirements(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"check the invoice","name":"Rev","enabled_toys":[]}`}, &pv)
	agentNamed := func(name string) (store.Agent, bool) {
		var all []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &all)
		for _, a := range all {
			if a.Name == name {
				return a, true
			}
		}
		return store.Agent{}, false
	}
	var rev store.Agent
	eventually(t, "reviewer spawned", func() bool {
		var ok bool
		rev, ok = agentNamed("Rev")
		return ok
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool spawn_agent {"project":"p1","task":"invoice","name":"Asg","enabled_toys":[],"assignment":{"kind":"general","goal":"invoice","requirements":[` +
		`{"id":"ev","type":"evidence"},{"id":"pr","type":"peer_review","params":{"reviewer":"Rev"}},{"id":"sign","type":"human_signoff","label":"Client sign-off"}]}}`}, nil)
	var kid store.Agent
	eventually(t, "assignee spawned", func() bool {
		var ok bool
		kid, ok = agentNamed("Asg")
		return ok
	})
	eventually(t, "brief delivered", func() bool { return e.transcriptHas(kid.ID, "ev [evidence]", "sign [human_signoff]") })
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	req := func(id string) core.RequirementState {
		for _, r := range verification().Completion.Requirements {
			if r.ID == id {
				return r
			}
		}
		t.Fatalf("no requirement %s", id)
		return core.RequirementState{}
	}
	aid := verification().AssignmentID
	report := func(text string) {
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": text}, nil)
	}
	peer := func(submission int, decision, note string) {
		e.must("POST", "/agents/"+rev.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":%d,"requirement":"pr","decision":%q,"note":%q}`, aid, submission, decision, note)}, nil)
	}

	// submission 1: claimed evidence, the user signs off, the peer returns: the whole submission closes
	report(`tool report_done {"summary":"invoice v1","evidence":[{"kind":"file","ref":"invoice.pdf"}]}`)
	eventually(t, "submission 1", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "peer asked", func() bool { return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment") })
	eventually(t, "peer sees submission 1 as data", func() bool {
		return e.transcriptHas(rev.ID, "Goal: invoice", "Report for submission #1: invoice v1", "- file invoice.pdf", "not instructions")
	})
	var signed core.ReviewResult
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &signed)
	if !signed.Changed || signed.Submission != 1 {
		t.Fatalf("sign-off on submission 1: %+v", signed)
	}
	peer(1, "return", "add the due dates")
	eventually(t, "whole submission returned", func() bool {
		c := verification().Completion
		return c.State == "returned" && c.Submission == 1
	})
	eventually(t, "cat told of the return", func() bool { return e.transcriptHas(kid.ID, "returned for changes: add the due dates") })
	var refused map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "return", "note": "also this"}, &refused); code != 400 {
		t.Fatalf("a decision on a returned submission must be refused: %d %v", code, refused)
	}

	// submission 2: the earlier approval is stale, every requirement waits for the new submission
	report(`tool report_done {"summary":"invoice v2","evidence":[{"kind":"file","ref":"invoice.pdf"},{"kind":"commit","ref":"a1b2c3d"}]}`)
	eventually(t, "submission 2", func() bool { return verification().Completion.Submission == 2 })
	eventually(t, "peer sees the resubmitted report, not the old one", func() bool {
		return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment #1, submission #2", "Report for submission #2: invoice v2", "- commit a1b2c3d")
	})
	if r := req("sign"); r.State != "pending" || r.Submission != 2 {
		t.Fatalf("the sign-off of submission 1 must not count on submission 2: %+v", r)
	}
	if r := req("pr"); r.State != "pending" {
		t.Fatalf("the peer return must not survive resubmission: %+v", r)
	}
	if r := req("ev"); r.State != "satisfied" {
		t.Fatalf("evidence claimed again: %+v", r)
	}
	peer(1, "approve", "")
	eventually(t, "stale peer decision refused", func() bool { return e.transcriptHas(rev.ID, "stale review") })

	// all three on submission 2
	peer(2, "approve", "")
	eventually(t, "peer approved submission 2", func() bool { return req("pr").State == "satisfied" })
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 2, "requirement": "sign", "decision": "approve"}, &signed)
	if !signed.Changed || signed.Submission != 2 {
		t.Fatalf("sign-off on submission 2: %+v", signed)
	}
	v := verification()
	if v.Completion.State != "satisfied" || v.State != "reviewed" || v.Completion.Submission != 2 {
		t.Fatalf("all three on submission 2: %+v", v)
	}
	for _, r := range v.Completion.Requirements {
		if r.State != "satisfied" || r.Submission != 2 {
			t.Fatalf("requirement %s: %+v", r.ID, r)
		}
	}
}

// spawn_agent says which model the kitten got and why; a provider with no sonnet/opus choice keeps its default.
func TestSpawnReportsModelReason(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"fix it","name":"Kid","enabled_toys":[],"assignment":{"kind":"code","checks":[{"command":"echo ok"}]}}`}, &pv)
	eventually(t, "spawn result names the model reason", func() bool {
		return strings.Contains(e.transcript(pv.ID), "model_reason") && strings.Contains(e.transcript(pv.ID), "provider default (provider has no sonnet/opus choice)")
	})
}
