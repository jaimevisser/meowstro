package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The tool list is part of every cat's permanent context; this guards its size.
func TestToolListSize(t *testing.T) {
	s := &Server{tools: allTools()}
	// purrvisor includes the five work_* queue tools (+1670 chars) and the four backlog_* tools (+1340 chars); land_work
	// replaced the advertised merge_agent_work (now hidden, still callable) within the same budget; backlog titles (+60) and
	// backlog_release (+340), "you may hold many" claims (+20), request_deploy (+250, the restart coordinator's one toy), send_message attachments (+90), spawn_agent attachments (+100), backlog_update and backlog_deps (+1090), land_work fresh + reuse note (+97)
	budgets := map[string]int{"purrvisor": 23470, "agent": 11790}
	for kind := range budgets {
		b, err := json.Marshal(map[string]any{"tools": toolEntries(s.Tools(kind))})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d tools, %d chars", kind, len(toolEntries(s.Tools(kind))), len(b))
		if len(b) > budgets[kind] {
			t.Errorf("%s tool list is %d chars, budget %d", kind, len(b), budgets[kind])
		}
	}
}

func TestToolEntriesHidesAliasButKeepsIt(t *testing.T) {
	var hidden bool
	for _, tl := range allTools() {
		if tl.Name == "post_to_feed" {
			hidden = tl.Hidden
		}
	}
	if !hidden {
		t.Fatal("post_to_feed should stay callable but not be advertised")
	}
	for _, e := range toolEntries(allTools()) {
		if e["name"] == "post_to_feed" {
			t.Fatal("post_to_feed is advertised in tools/list")
		}
	}
}

func TestRenderIsCompact(t *testing.T) {
	got := render(map[string]any{"a": []int{1, 2}, "b": "x"})
	if strings.Contains(got, "\n") || strings.Contains(got, "  ") {
		t.Fatalf("render should be compact JSON, got %q", got)
	}
}

func TestCanvasRowsCompactsNotes(t *testing.T) {
	items := []store.CanvasItem{
		{ID: "n1", ProjectID: "p", Type: "note", X: 10, Y: 20, W: 280, H: 180, Z: 2, Data: json.RawMessage(`{"title":"T","text":"body"}`)},
		{ID: "f1", ProjectID: "p", Type: "file", Data: json.RawMessage(`{"title":"F","path":"a.go"}`)},
	}
	b, _ := json.Marshal(canvasRows(items, false))
	if s := string(b); strings.Contains(s, `"x"`) || strings.Contains(s, "project_id") || !strings.Contains(s, `"text":"body"`) {
		t.Fatalf("compact note without layout: %s", s)
	}
	if s := string(b); !strings.Contains(s, `"data":{"title":"F","path":"a.go"}`) {
		t.Fatalf("non-note items should keep their data: %s", s)
	}
	b, _ = json.Marshal(canvasRows(items, true))
	if s := string(b); !strings.Contains(s, `"project_id":"p"`) || !strings.Contains(s, `"x":10`) || !strings.Contains(s, `"z":2`) {
		t.Fatalf("layout should include geometry: %s", s)
	}
}

func TestCompactContentClipsToolResults(t *testing.T) {
	long := strings.Repeat("é", 400) // 800 bytes
	content := json.RawMessage(`[{"type":"tool_result","text":"` + long + `"}]`)
	var blocks []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(compactContent("tool_result", content, false), &blocks); err != nil {
		t.Fatalf("clipped content is not valid JSON: %v", err)
	}
	if got := blocks[0].Text; len(got) > toolResultMax+len("…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("tool result not clipped: %d bytes", len(got))
	}
	if string(compactContent("tool_result", content, true)) != string(content) {
		t.Fatal("full=true must not clip")
	}
	text := json.RawMessage(`[{"type":"text","text":"` + long + `"}]`)
	if string(compactContent("assistant", text, false)) != string(text) {
		t.Fatal("non-tool text must not be clipped")
	}
}

func TestPathMatchAndDiffFilter(t *testing.T) {
	cases := []struct {
		p, filter string
		want      bool
	}{
		{"a/b.go", "", true},
		{"a/b.go", "a/b.go", true},
		{"a/b.go", "./a/", true},
		{"a/b.go", "a", true},
		{"ab/c.go", "a", false},
		{"a/b.go", "a/b", false},
	}
	for _, c := range cases {
		if got := pathMatch(c.p, c.filter); got != c.want {
			t.Errorf("pathMatch(%q,%q)=%v, want %v", c.p, c.filter, got, c.want)
		}
	}
	diff := "diff --git a/x.go b/x.go\n+one\ndiff --git a/y/z.go b/y/z.go\n+two\n"
	got := keepDiffFiles(diff, []string{"y/z.go"})
	if strings.Contains(got, "x.go") || !strings.Contains(got, "+two") {
		t.Fatalf("keepDiffFiles kept the wrong sections: %q", got)
	}
}

func TestIsSlashCommand(t *testing.T) {
	for text, want := range map[string]bool{
		"/new":                    true,
		"/compact focus on tests": true,
		"/NEW":                    true,
		"/nope":                   false,
		"new":                     false,
		"/":                       false,
		"hello /new":              false,
	} {
		if got := isSlashCommand("agent", text); got != want {
			t.Errorf("isSlashCommand(%q)=%v, want %v", text, got, want)
		}
	}
}

func TestAgentRowOmitsEmptyFields(t *testing.T) {
	b, _ := json.Marshal(agentRow{ID: "a1", Name: "Kid", Kind: "agent", Status: "idle"})
	if s := string(b); strings.Contains(s, "Branch") || strings.Contains(s, "Files") || strings.Contains(s, "StatusText") {
		t.Fatalf("empty fields should be omitted: %s", s)
	}
}

func TestAgentRowContextFields(t *testing.T) {
	b, _ := json.Marshal(agentRow{ID: "a1", Name: "Kid", Kind: "agent", Status: "idle"})
	if s := string(b); strings.Contains(s, "context_") {
		t.Fatalf("unknown context (0) must be omitted from list_agents: %s", s)
	}
	b, _ = json.Marshal(agentRow{ID: "a1", Name: "Kid", Kind: "agent", Status: "idle", ContextTokens: 12345, ContextWindow: 200000})
	if s := string(b); !strings.Contains(s, `"context_tokens":12345`) || !strings.Contains(s, `"context_window":200000`) {
		t.Fatalf("known context missing: %s", s)
	}
}

func TestAgentRowVerificationFields(t *testing.T) {
	b, _ := json.Marshal(agentRow{ID: "a1", Name: "Kid", Kind: "agent", Status: "idle"})
	if s := string(b); strings.Contains(s, "verification") {
		t.Fatalf("no active assignment must add no verification fields: %s", s)
	}
	b, _ = json.Marshal(agentRow{ID: "a1", Name: "Kid", Kind: "agent", Status: "idle", Verification: "unverified", VerificationReason: "check build: missing"})
	if s := string(b); !strings.Contains(s, `"verification":"unverified","verification_reason":"check build: missing"`) {
		t.Fatalf("verification summary missing: %s", s)
	}
}

func TestCapDiffAndExcluded(t *testing.T) {
	d := strings.Repeat("+line\n", 100)
	if got := capDiff(d, len(d)); got != d {
		t.Fatal("under the cap must be untouched")
	}
	got := capDiff(d, 60)
	if !strings.HasPrefix(got, strings.Repeat("+line\n", 9)+"+line\n…") || !strings.Contains(got, "more lines; use path") || !strings.Contains(got, "(cut, 90 more") {
		t.Fatalf("cap: %q", got)
	}
	for p, want := range map[string]bool{"go.sum": true, "a/b/x.lock": true, "docs/a.md": true, "src/a.go": false} {
		if excluded(p, []string{"go.sum", "*.lock", "docs"}) != want {
			t.Errorf("excluded(%q) != %v", p, want)
		}
	}
}

func TestCanvasIndex(t *testing.T) {
	items := []store.CanvasItem{
		{ID: "n1", Type: "note", Data: json.RawMessage(`{"title":"Plan","text":"abcd"}`)},
		{ID: "n2", Type: "note", Data: json.RawMessage(`{"text":"\nfirst line\nsecond"}`)},
		{ID: "f1", Type: "file", Data: json.RawMessage(`{"path":"src/a.go"}`)},
		{ID: "t1", Type: "terminal", Data: json.RawMessage(`{}`)},
	}
	rows := canvasIndex(items, "", "")
	want := []canvasIndexRow{{"n1", "note", "Plan", 4}, {"n2", "note", "first line", 18}, {"f1", "file", "a.go", 19}, {"t1", "terminal", "terminal", 2}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("index: %+v", rows)
	}
	if got := canvasIndex(items, "note", "PLAN"); len(got) != 1 || got[0].ID != "n1" {
		t.Fatalf("filters: %+v", got)
	}
}

// A report on an assignment that was superseded says so, with that assignment's number and its own verdict.
func TestEvidenceLabelsSupersededReport(t *testing.T) {
	ver := core.Verification{State: "unverified", Reasons: []string{"no check bound"}, AssignmentSeq: 1, Superseded: true}
	if got := evidenceText(core.ReportEvidence{}, ver); !strings.Contains(got, "Assignment #1 superseded; its verification: unverified (no check bound).") {
		t.Fatalf("superseded label missing:\n%s", got)
	}
	ver.Superseded = false
	if got := evidenceText(core.ReportEvidence{}, ver); strings.Contains(got, "superseded") {
		t.Fatalf("active report mislabelled:\n%s", got)
	}
}

func TestAssignmentSchemasHaveScope(t *testing.T) {
	for name, s := range map[string]string{"assignment": assignmentSchema, "spawn": spawnSchema} {
		if !strings.Contains(s, `"scope":{"type":"string"`) {
			t.Fatalf("%s schema lacks scope", name)
		}
	}
}

// Tasks of the active assignment and other tasks are labelled apart, empty reasons leave no "()", and commands never show.
func TestEvidenceTextSeparatesBoundTasks(t *testing.T) {
	zero, one := 0, 1
	ev := core.ReportEvidence{Checks: []core.CheckRun{
		{TaskID: "tb", State: "exited", ExitCode: &zero, AssignmentID: "a1"},
		{TaskID: "to", State: "exited", ExitCode: &one},
		{TaskID: "tx", State: "exited", ExitCode: &zero, AssignmentID: "a0"},
	}}
	got := evidenceText(ev, core.Verification{State: "none", AssignmentID: "a1"})
	if strings.Contains(got, "()") || !strings.Contains(got, "Verification: none.\n") {
		t.Fatalf("empty parentheses:\n%s", got)
	}
	bi, oi := strings.Index(got, "Tasks bound to this assignment"), strings.Index(got, "Other tasks, not bound")
	if bi < 0 || oi < bi || strings.Contains(got, "istorical") {
		t.Fatalf("labels:\n%s", got)
	}
	if tb, to, tx := strings.Index(got, "task tb"), strings.Index(got, "task to"), strings.Index(got, "task tx"); !(bi < tb && tb < oi && oi < to && oi < tx) {
		t.Fatalf("task placement:\n%s", got)
	}
	got = evidenceText(core.ReportEvidence{Checks: ev.Checks[1:2]}, core.Verification{State: "unverified", Reasons: []string{"r"}, AssignmentID: "a1"})
	if strings.Contains(got, "Tasks bound") || !strings.Contains(got, "Verification: unverified (r).") {
		t.Fatalf("only other tasks:\n%s", got)
	}
}

func TestAssignmentSchemaHasGeneralFields(t *testing.T) {
	for _, f := range []string{`"general"`, `"constraints"`, `"deliverables"`, `"requirements"`, `"supervisor_review"`} {
		if !strings.Contains(assignmentSchema, f) || !strings.Contains(spawnSchema, f) {
			t.Fatalf("schemas lack %s", f)
		}
	}
	for _, tl := range allTools() {
		if tl.Name == "message_agent" && !strings.Contains(tl.Schema, `"requirements"`) {
			t.Fatal("message_agent lacks requirements")
		}
	}
}
