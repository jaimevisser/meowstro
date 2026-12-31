package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

type kLogPage struct {
	Entries []core.LogEntry `json:"entries"`
	Next    *string         `json:"next"`
}

func TestKnowledge(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	evs, unsub := e.m.Bus.Subscribe()
	defer unsub()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "p2"}, &other)
	mem := filepath.Join(e.m.Cfg.DataDir, "memory")

	// seeded manuals, README rules
	var ms []core.ManualInfo
	e.must("GET", "/knowledge/manuals", nil, &ms)
	if len(ms) != 2 || ms[0].Name != "briefing-kittens" || ms[1].Name != "git-gotchas" || !strings.HasPrefix(ms[1].Description, "Use when") || ms[1].UpdatedAt == 0 {
		t.Fatalf("seeded manuals: %+v", ms)
	}
	var mi core.ManualInfo
	e.must("GET", "/knowledge/manuals/README", nil, &mi)
	if mi.Name != "README" || !strings.Contains(mi.Body, "git-gotchas") {
		t.Fatalf("README: %+v", mi)
	}
	if c := e.do("DELETE", "/knowledge/manuals/README", nil, nil); c != 400 {
		t.Fatalf("delete README: %d", c)
	}
	if c := e.do("GET", "/knowledge/manuals/nope", nil, nil); c != 404 {
		t.Fatalf("unknown manual: %d", c)
	}
	// manual CRUD
	if c := e.do("PUT", "/knowledge/manuals/Bad_Name", map[string]string{"body": "x"}, nil); c != 400 {
		t.Fatalf("bad name: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/empty", map[string]string{"body": " "}, nil); c != 400 {
		t.Fatalf("empty body: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/huge", map[string]string{"body": strings.Repeat("x", core.MaxManualBytes+1)}, nil); c != 413 {
		t.Fatalf("huge body: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/ci-quirks", map[string]string{"body": "# Use when CI is flaky\nzebrafish note"}, &mi); c != 201 || mi.Description != "Use when CI is flaky" {
		t.Fatalf("create: %d %+v", c, mi)
	}
	if c := e.do("PUT", "/knowledge/manuals/ci-quirks", map[string]string{"body": "Use when CI is flaky\nzebrafish note v2"}, &mi); c != 200 || !strings.Contains(mi.Body, "v2") {
		t.Fatalf("replace: %d %+v", c, mi)
	}
	if c := e.do("PUT", "/knowledge/manuals/README", map[string]string{"body": "# Manuals\n- ci-quirks"}, nil); c != 200 {
		t.Fatalf("replace README: %d", c)
	}
	var hits []store.SearchHit
	e.must("GET", "/search?q=zebrafish", nil, &hits)
	if len(hits) != 1 || hits[0].Kind != "manual" || hits[0].RefID != "ci-quirks" {
		t.Fatalf("manual search: %+v", hits)
	}
	if c := e.do("DELETE", "/knowledge/manuals/ci-quirks", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.do("GET", "/knowledge/manuals/ci-quirks", nil, nil); c != 404 {
		t.Fatalf("deleted manual: %d", c)
	}
	e.must("GET", "/search?q=zebrafish", nil, &hits)
	if len(hits) != 0 {
		t.Fatalf("deleted manual still searchable: %+v", hits)
	}

	// UI notes: scope rules, truncation
	var created struct {
		Entry     core.LogEntry
		Truncated bool
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "  ", "scope": "general"}, nil); c != 400 {
		t.Fatalf("empty note: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "project"}, nil); c != 400 {
		t.Fatalf("project scope without project: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "project", "project": "nope"}, nil); c != 404 {
		t.Fatalf("unknown project: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "weird"}, nil); c != 400 {
		t.Fatalf("bad scope: %d", c)
	}
	long := strings.Repeat("ä", 450)
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "line one\nline two " + long, "scope": "project", "project": proj.ID}, &created); c != 201 ||
		!created.Truncated || utf8.RuneCountInString(created.Entry.Text) != core.MaxLogText || strings.Contains(created.Entry.Text, "\n") ||
		created.Entry.Cat != "User" || created.Entry.Project != proj.ID || created.Entry.Scope != "project" {
		t.Fatalf("user note: %d %+v", c, created)
	}
	file := filepath.Join(mem, "projects", "p1", "log", created.Entry.Date+"-user-"+e.tag()+".md")
	if b, err := os.ReadFile(file); err != nil || !regexp.MustCompile(`^\d\d:\d\d > \[User\] line one line two `).Match(b) {
		t.Fatalf("log file: %v %q", err, b)
	}
	if !strings.HasSuffix(created.Entry.ID, "-user-"+e.tag()+".md:1") || !strings.HasPrefix(created.Entry.ID, "projects/p1/log/") {
		t.Fatalf("entry id: %s", created.Entry.ID)
	}

	// cats log: a kitten (project defaulting), a Purrvisor (primary project, then general), explicit general
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"tool log_note {\\\"text\\\":\\\"kitten fact\\\"}\\ntool read_manual {}\",\"name\":\"Kid\",\"enabled_toys\":[]}\n" +
			"tool log_note {\"text\":\"pv fact\"}\ntool log_note {\"text\":\"gen fact\",\"scope\":\"general\"}"}, &pv)
	defer func() {
		if t.Failed() {
			t.Log(e.toolResults(pv.ID))
			var ks []store.Agent
			e.must("GET", "/agents?kind=agent", nil, &ks)
			for _, k := range ks {
				t.Log(e.toolResults(k.ID))
			}
		}
	}()
	eventually(t, "cats logged", func() bool {
		var p kLogPage
		e.must("GET", "/knowledge/logs?q=fact", nil, &p)
		return len(p.Entries) == 3
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	eventually(t, "kid read manuals", func() bool {
		return strings.Contains(strings.Join(e.toolResults(kids[0].ID), "\n"), "git-gotchas: Use when")
	})
	var p kLogPage
	e.must("GET", "/knowledge/logs?q=fact", nil, &p)
	got := map[string]core.LogEntry{}
	for _, en := range p.Entries {
		got[en.Text] = en
	}
	if g := got["kitten fact"]; g.Cat != "Kid" || g.Project != proj.ID || g.Scope != "project" {
		t.Fatalf("kitten entry: %+v", g)
	}
	if g := got["pv fact"]; g.Cat != "Whiskers" || g.Project != proj.ID || g.Scope != "project" {
		t.Fatalf("purrvisor entry: %+v", g)
	}
	if g := got["gen fact"]; g.Cat != "Whiskers" || g.Project != "" || g.Scope != "general" {
		t.Fatalf("general entry: %+v", g)
	}
	if _, err := os.Stat(filepath.Join(mem, "general", "log", got["gen fact"].Date+"-whiskers-"+e.tag()+".md")); err != nil {
		t.Fatal(err)
	}
	// results of a truncated cat note say so
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool log_note {\"text\":\"" + strings.Repeat("y", 500) + "\"}"}, nil)
	eventually(t, "truncation reported", func() bool { return strings.Contains(strings.Join(e.toolResults(pv.ID), "\n"), `"truncated":true`) })

	// filters
	e.must("GET", "/knowledge/logs?scope=general", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].Text != "gen fact" {
		t.Fatalf("general: %+v", p.Entries)
	}
	e.must("GET", "/knowledge/logs?project="+proj.ID+"&cat=Kid", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].Text != "kitten fact" {
		t.Fatalf("cat filter: %+v", p.Entries)
	}
	e.must("GET", "/knowledge/logs?project="+other.ID, nil, &p)
	if len(p.Entries) != 0 || p.Next != nil {
		t.Fatalf("other project: %+v", p)
	}
	var cats []string
	e.must("GET", "/knowledge/cats?project="+proj.ID, nil, &cats)
	if strings.Join(cats, ",") != "Kid,User,Whiskers" {
		t.Fatalf("cats: %v", cats)
	}
	e.must("GET", "/knowledge/cats", nil, &cats)
	if len(cats) != 3 {
		t.Fatalf("cats all: %v", cats)
	}
	if c := e.do("GET", "/knowledge/logs?project=nope", nil, nil); c != 404 {
		t.Fatalf("unknown project: %d", c)
	}
	for _, bad := range []string{"limit=0", "limit=201", "limit=x", "scope=x", "before=%25%25"} {
		if c := e.do("GET", "/knowledge/logs?"+bad, nil, nil); c != 400 {
			t.Fatalf("%s: %d", bad, c)
		}
	}

	// paging with many same-minute entries: no entry repeated or skipped
	for i := 0; i < 7; i++ {
		e.must("POST", "/knowledge/logs", map[string]any{"text": fmt.Sprintf("paged note %d", i), "scope": "general"}, nil)
	}
	var seen []string
	before := ""
	for pages := 0; pages < 20; pages++ {
		var pg kLogPage
		e.must("GET", "/knowledge/logs?q=paged&limit=3&before="+before, nil, &pg)
		for _, en := range pg.Entries {
			seen = append(seen, en.Text)
		}
		if pg.Next == nil {
			break
		}
		before = *pg.Next
	}
	if len(seen) != 7 || seen[0] != "paged note 6" || seen[6] != "paged note 0" {
		t.Fatalf("paging: %v", seen)
	}

	// search kinds and the event
	e.must("GET", "/search?q=kitten", nil, &hits)
	foundLog := false
	for _, h := range hits {
		foundLog = foundLog || (h.Kind == "log" && strings.HasPrefix(h.RefID, "projects/p1/log/"))
	}
	if !foundLog {
		t.Fatalf("log search: %+v", hits)
	}
	kinds := map[string]bool{}
	timeout := time.After(2 * time.Second)
loop:
	for {
		select {
		case ev := <-evs:
			if ev.Type == "knowledge.updated" {
				var pl map[string]string
				json.Unmarshal(ev.Payload, &pl)
				kinds[pl["kind"]] = true
			}
		case <-timeout:
			break loop
		}
	}
	if !kinds["log"] || !kinds["manual"] {
		t.Fatalf("knowledge.updated events: %v", kinds)
	}

	// the repo is git: writes are committed in batches, authored by the node
	eventually(t, "committed", func() bool {
		out, _ := exec.Command("git", "-C", mem, "log", "--format=%an|%s").Output()
		return strings.Contains(string(out), "Meowstro|") && strings.Contains(string(out), "log: ")
	})
}

// The index is rebuilt from the files at start, even when it was lost.
func TestKnowledgeRebuild(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mem := filepath.Join(e.m.Cfg.DataDir, "memory")
	dir := filepath.Join(mem, "general", "log")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "2026-01-02-hand.md"), []byte("not a line\n09:05 > [Hand] edited by hand\n"), 0o644)
	var p kLogPage
	e.must("GET", "/knowledge/logs?q=hand", nil, &p)
	if len(p.Entries) != 0 {
		t.Fatalf("not indexed yet: %+v", p.Entries)
	}
	e.m.InitKnowledgeForTest()
	e.must("GET", "/knowledge/logs?q=hand", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].ID != "general/log/2026-01-02-hand.md:2" || p.Entries[0].Cat != "Hand" || p.Entries[0].Date != "2026-01-02" {
		t.Fatalf("rebuilt: %+v", p.Entries)
	}
}
