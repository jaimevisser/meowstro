package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestPurrvisorSpawnsAgents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"context": "You lead.", "settings": map[string]any{"max_children": 1},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say child working\",\"name\":\"Kid\",\"enabled_toys\":[]}\ntool spawn_agent {\"project\":\"p1\",\"task\":\"say second\",\"enabled_toys\":[]}"}, &pv)
	if pv.WorktreePath == "" || pv.Branch == "" || !strings.HasPrefix(pv.Branch, "purrvisor/whiskers-") || pv.Kind != "purrvisor" || len(pv.ProjectIDs) != 1 {
		t.Fatalf("purrvisor %+v", pv)
	}
	eventually(t, "child spawned and limit enforced", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "agent_id") && strings.Contains(tr, "max child agents")
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	if len(kids) != 1 || kids[0].Name != "Kid" || kids[0].ParentID != pv.ID {
		t.Fatalf("kids %+v", kids)
	}
	eventually(t, "child idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kids[0].ID, nil, &a)
		return a.Status == "idle"
	})
	// child finishes -> report_done pokes the Purrvisor
	e.must("POST", "/agents/"+kids[0].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all good"}`}, nil)
	eventually(t, "parent poked about completion", func() bool { return strings.Contains(e.transcript(pv.ID), "Kid finished: all good") })
	eventually(t, "child done", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kids[0].ID, nil, &a)
		return a.Status == "done"
	})
	// plain agents cannot use purrvisor-only tools
	e.must("POST", "/agents/"+kids[0].ID+"/messages", map[string]string{"text": `tool list_nodes`}, nil)
	eventually(t, "forbidden for plain agent", func() bool { return strings.Contains(e.transcript(kids[0].ID), "forbidden") })
}

func TestEscalationPurrsAndShellMirror(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"bash echo hi\",\"name\":\"Kid\",\"enabled_toys\":[\"builtin_shell\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]

	// parent_name: the kitten carries its Purrvisor's name (get + list), a parentless agent has "", and it survives archiving the parent
	var kidGot store.Agent
	e.must("GET", "/agents/"+kid.ID, nil, &kidGot)
	if kidGot.ParentID != pv.ID || kidGot.ParentName != "Whiskers" || kid.ParentName != "Whiskers" {
		t.Fatalf("parent_name: get %q list %q", kidGot.ParentName, kid.ParentName)
	}
	var pvGot store.Agent
	e.must("GET", "/agents/"+pv.ID, nil, &pvGot)
	if pvGot.ParentName != "" {
		t.Fatalf("parentless agent has parent_name %q", pvGot.ParentName)
	}

	// a kitten's question goes to its Purrvisor, not the user
	eventually(t, "kid idle", func() bool { var a store.Agent; e.must("GET", "/agents/"+kid.ID, nil, &a); return a.Status == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"tabs or spaces?"}`}, nil)
	eventually(t, "purrvisor asked", func() bool { return strings.Contains(e.transcript(pv.ID), "tabs or spaces?") })
	var hairballs []store.FeedItem
	e.must("GET", "/feed?state=open", nil, &hairballs)
	if len(hairballs) != 0 {
		t.Fatalf("kitten question leaked to the user: %+v", hairballs)
	}

	// the Purrvisor escalates -> Hairball; progress updates -> Purrs
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"ship it?\"}\ntool post_purr {\"title\":\"Halfway\",\"markdown\":\"2 of 4 done\"}"}, nil)
	eventually(t, "hairball", func() bool { e.must("GET", "/feed?state=open", nil, &hairballs); return len(hairballs) == 1 })
	if hairballs[0].Kind != "question" {
		t.Fatalf("hairball %+v", hairballs[0])
	}
	var purrs []store.FeedItem
	eventually(t, "purr", func() bool { e.must("GET", "/feed?kind=purr", nil, &purrs); return len(purrs) == 1 })
	if purrs[0].Title != "Halfway" || purrs[0].AgentName != "Whiskers" {
		t.Fatalf("purr %+v", purrs[0])
	}

	// `text` is accepted as an alias for `markdown`; a call with no usable body is rejected, not stored as an empty "Message"
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool post_purr {\"foo\":\"nothing usable\"}\ntool post_purr {\"text\":\"alias works\"}\ntool post_purr {\"title\":\"Done\",\"markdown\":\"all done\"}"}, nil)
	eventually(t, "more purrs", func() bool { e.must("GET", "/feed?kind=purr", nil, &purrs); return len(purrs) >= 3 })
	time.Sleep(200 * time.Millisecond)
	e.must("GET", "/feed?kind=purr", nil, &purrs)
	if len(purrs) != 3 {
		t.Fatalf("want 3 purrs (empty one rejected): %+v", purrs)
	}
	for _, p := range purrs {
		if p.Body == "" {
			t.Fatalf("purr with empty body: %+v", p)
		}
	}

	// titles are sanitised to one plain line, whatever markdown the agent put in them
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool post_purr {"title":"**Done:** fixed ` + "`snake_case_name`" + ` in [the docs](http://x)","markdown":"body"}
tool post_purr {"markdown":"# Heading with *emphasis*\nmore text"}`}, nil)
	eventually(t, "clean titles", func() bool {
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		have := map[string]bool{}
		for _, p := range purrs {
			have[p.Title] = true
		}
		return have["Done: fixed snake_case_name in the docs"] && have["Heading with emphasis"]
	})

	// archive the Purrvisor: the kitten still resolves its parent's name
	e.must("DELETE", "/agents/"+pv.ID, nil, nil)
	e.must("GET", "/agents/"+kid.ID, nil, &kidGot)
	if kidGot.ParentName != "Whiskers" {
		t.Fatalf("parent_name after archiving parent: %q", kidGot.ParentName)
	}
}

// A supervised kitten reports and asks for reviews through its Purrvisor, not the user's feed; an unsupervised one
// still posts the purr and the diff Hairball.
func TestSupervisedReportsGoToPurrvisor(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[\"request_review\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kid.ID, nil, &a)
		return a.Status == "idle" && a.WorktreePath != ""
	})
	var kidNow store.Agent
	e.must("GET", "/agents/"+kid.ID, nil, &kidNow)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "a.txt"), []byte("hi\n"), 0o644)
	eventually(t, "kid changes seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files > 0 })

	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool request_review {"message":"please look"}`}, nil)
	eventually(t, "purrvisor poked for review", func() bool { return strings.Contains(e.transcript(pv.ID), "asks for a review") })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all done"}`}, nil)
	eventually(t, "purrvisor told", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Kid finished: all done") && strings.Contains(tr, "Observed: 1 file changed vs base")
	})
	eventually(t, "kid done", func() bool { var a store.Agent; e.must("GET", "/agents/"+kid.ID, nil, &a); return a.Status == "done" })
	var items, purrItems []store.FeedItem
	e.must("GET", "/feed?state=open", nil, &items)
	e.must("GET", "/feed?kind=purr", nil, &purrItems)
	for _, it := range append(items, purrItems...) {
		if it.AgentID == kid.ID {
			t.Fatalf("supervised kitten posted to the feed: %+v", it)
		}
	}

	// unsupervised: purr + diff Hairball as before
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	os.WriteFile(filepath.Join(solo.WorktreePath, "b.txt"), []byte("hi\n"), 0o644)
	eventually(t, "solo changes seen", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Changes.Files > 0 })
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo purr and diff", func() bool {
		var purrs, open []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		e.must("GET", "/feed?state=open", nil, &open)
		purr, diff := false, false
		for _, it := range append(purrs, open...) {
			if it.AgentID == solo.ID {
				purr = purr || it.Kind == "purr"
				diff = diff || it.Kind == "diff"
			}
		}
		return purr && diff
	})
}

// A kitten that reports done right after its last edit must be reported with its real change count, not the
// 3 s cached one (the Purrvisor decides on "no file changes" whether a review is due).
func TestSupervisedReportUsesFreshChanges(t *testing.T) {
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
	var now store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &now)
		return now.Status == "idle" && now.WorktreePath != ""
	})
	e.must("GET", "/agents/"+kid.ID, nil, &now) // caches "0 files"
	if now.Changes.Files != 0 {
		t.Fatalf("expected a clean worktree: %+v", now.Changes)
	}
	if err := os.WriteFile(filepath.Join(now.WorktreePath, "late.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"edited just now"}`}, nil)
	eventually(t, "purrvisor told the real count", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Kid finished: edited just now") && strings.Contains(tr, "Observed: 1 file changed vs base")
	})
}

// Purrvisors get compact tool output: get_diff with stat and a path filter, and a bounded transcript page.
func TestPurrvisorCompactToolOutputs(t *testing.T) {
	slowTest(t)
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
	var kidNow store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kidNow)
		return kidNow.Status == "idle" && kidNow.WorktreePath != ""
	})
	os.MkdirAll(filepath.Join(kidNow.WorktreePath, "dir"), 0o755)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "dir", "a.txt"), []byte("hi\n"), 0o644)
	eventually(t, "kid changes seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files > 0 })

	// the spawn_agent call of the Purrvisor's first turn has a result of its own, and it can land after the kid exists:
	// without this wait, call would take it for the result of its own tool call
	eventually(t, "spawn result", func() bool { return len(e.toolResults(pv.ID)) == 1 })
	call := func(text string) string {
		n := len(e.toolResults(pv.ID))
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": text}, nil)
		var res []string
		eventually(t, "tool result: "+text, func() bool { res = e.toolResults(pv.ID); return len(res) > n })
		return res[len(res)-1]
	}

	var stat struct {
		Files []struct {
			Path  string `json:"path"`
			Added int    `json:"added"`
		} `json:"files"`
	}
	json.Unmarshal([]byte(call(`tool get_diff {"agent_id":"`+kid.ID+`","stat":true}`)), &stat)
	if len(stat.Files) != 1 || stat.Files[0].Path != "dir/a.txt" || stat.Files[0].Added != 1 {
		t.Fatalf("stat: %+v", stat)
	}
	// small patch: returned as plain text, with or without path
	for _, args := range []string{`"path":"dir"`, `"patch":true`, `"exclude":["*.md"]`} {
		if out := call(`tool get_diff {"agent_id":"` + kid.ID + `",` + args + `}`); !strings.Contains(out, "+hi") || strings.HasPrefix(out, "{") {
			t.Fatalf("get_diff %s: %q", args, out)
		}
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","path":"other"}`); !strings.Contains(out, "no changes") {
		t.Fatalf("filter matching nothing: %q", out)
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","exclude":["dir"]}`); !strings.Contains(out, "no changes") {
		t.Fatalf("excluded everything: %q", out)
	}
	// big patch: stat and a hint by default; the whole patch with patch:true, capped; one file with path
	big := strings.Repeat("line of text to fill the patch\n", 1000)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "big.txt"), []byte(big), 0o644)
	eventually(t, "big seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files == 2 })
	var hint struct {
		Files []struct{ Path string } `json:"files"`
		Hint  string                  `json:"hint"`
	}
	json.Unmarshal([]byte(call(`tool get_diff {"agent_id":"`+kid.ID+`"}`)), &hint)
	if len(hint.Files) != 2 || !strings.Contains(hint.Hint, "1001 lines changed in 2 files") {
		t.Fatalf("big diff default: %+v", hint)
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","patch":true}`); !strings.Contains(out, "+line of text") || strings.HasPrefix(out, "{") { // the harness clips results to 8 KB
		t.Fatalf("patch cap: %d bytes", len(out))
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","path":"dir/a.txt"}`); !strings.Contains(out, "+hi") || strings.Contains(out, "big.txt") {
		t.Fatalf("path on a big diff: %q", out)
	}

	// canvas_list: index only, one item in full with id
	body := strings.Repeat("long note text ", 100)
	call(`tool canvas_add {"project":"p1","type":"note","data":{"title":"Plan","text":"` + body + `"}}`)
	var idx struct {
		Items []struct {
			ID, Type, Title string
			Bytes           int
		} `json:"items"`
	}
	raw := call(`tool canvas_list {"project":"p1"}`)
	json.Unmarshal([]byte(raw), &idx)
	if len(idx.Items) != 1 || idx.Items[0].Title != "Plan" || idx.Items[0].Bytes != len(body) || strings.Contains(raw, "long note") {
		t.Fatalf("canvas index: %s", raw)
	}
	if full := call(`tool canvas_list {"project":"p1","id":"` + idx.Items[0].ID + `"}`); !strings.Contains(full, `"text":"long note text`) {
		t.Fatalf("canvas item by id: %s", full)
	}
	if bad := call(`tool canvas_list {"project":"p1","id":"nope"}`); !strings.Contains(bad, "no canvas item") {
		t.Fatalf("unknown id: %s", bad)
	}

	var page []struct {
		Seq int `json:"seq"`
	}
	json.Unmarshal([]byte(call(`tool read_agent_transcript {"agent":"Kid","limit":2}`)), &page)
	if len(page) != 2 || page[0].Seq >= page[1].Seq {
		t.Fatalf("limit=2 page: %+v", page)
	}
	var older []struct {
		Seq int `json:"seq"`
	}
	json.Unmarshal([]byte(call(`tool read_agent_transcript {"agent":"Kid","limit":1,"before":`+fmt.Sprint(page[1].Seq)+`}`)), &older)
	if len(older) != 1 || older[0].Seq != page[0].Seq {
		t.Fatalf("before cursor: %+v (page %+v)", older, page)
	}
}

func TestMergeApprovalReleasesMerge(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool spawn_agent {"project":"p1","task":"say hi","name":"Kid","enabled_toys":[]}`}, &pv)
	var kid store.Agent
	eventually(t, "kid spawned", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?project_id="+proj.ID, nil, &kids)
		for _, k := range kids {
			if k.Name == "Kid" {
				kid = k
			}
		}
		return kid.ID != ""
	})
	eventually(t, "kid worktree", func() bool { // the list view has no worktree path; the worktree appears while the kitten spawns
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		return kid.WorktreePath != ""
	})
	e.waitOn("kid idle", func() bool { return e.settled(kid.ID) && e.settled(pv.ID) })
	merge := func() {
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool merge_agent_work {"agent":"Kid"}`}, nil)
	}
	openMerges := func() []store.FeedItem {
		var all, out []store.FeedItem
		e.must("GET", "/feed?state=open", nil, &all)
		for _, f := range all {
			if f.Kind == "diff" && strings.Contains(string(f.DiffRef), `"action":"merge"`) {
				out = append(out, f)
			}
		}
		return out
	}
	mainHas := func(file string) bool {
		p, err := e.m.DB.GetProject(context.Background(), proj.ID)
		if err != nil || len(p.Replicas) == 0 || p.Replicas[0].RepoPath == "" {
			t.Fatalf("project repo path: %+v %v", p.Replicas, err)
		}
		out, err := exec.Command("git", "-C", p.Replicas[0].RepoPath, "show", "main:"+file).CombinedOutput()
		return err == nil && len(out) > 0
	}

	// 1. no can_merge: a hairball for the kitten, recording who asked; a repeated call returns the same one
	os.WriteFile(filepath.Join(kid.WorktreePath, "one.txt"), []byte("1\n"), 0o644)
	merge()
	eventually(t, "merge request", func() bool { return len(openMerges()) == 1 })
	first := openMerges()[0]
	if !strings.Contains(string(first.DiffRef), pv.ID) {
		t.Fatalf("requester not recorded: %s", first.DiffRef)
	}
	eventually(t, "boss idle", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "second call answered", func() bool { return strings.Count(e.transcript(pv.ID), first.ID) >= 2 })
	if got := openMerges(); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("duplicate call must return the same feed item: %+v", got)
	}
	if mainHas("one.txt") {
		t.Fatal("merged before approval")
	}

	// 2. Request changes: nothing merged, the Purrvisor is told
	e.must("POST", "/feed/"+first.ID+"/answer", map[string]string{"answer": "Request changes"}, nil)
	eventually(t, "boss told", func() bool { return strings.Contains(e.transcript(pv.ID), "The work was NOT merged") })
	if mainHas("one.txt") {
		t.Fatal("merged although changes were requested")
	}
	if strings.Contains(e.transcript(kid.ID), "User answered") {
		t.Fatal("the kitten must not be poked for a Purrvisor's merge request")
	}

	// 3. Approve: the merge happens and the Purrvisor gets the result
	eventually(t, "boss idle again", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "new merge request", func() bool { return len(openMerges()) == 1 })
	second := openMerges()[0]
	if second.ID == first.ID {
		t.Fatal("an answered request must not be reused")
	}
	e.must("POST", "/feed/"+second.ID+"/answer", map[string]string{"answer": "Approve"}, nil)
	eventually(t, "boss told of the merge", func() bool {
		return strings.Contains(e.transcript(pv.ID), "User approved; merged Kid's work into main")
	})
	if !mainHas("one.txt") {
		t.Fatal("approved work was not merged into main")
	}

	// 4. approving a request whose work is already merged reports nothing to merge
	os.WriteFile(filepath.Join(kid.WorktreePath, "two.txt"), []byte("2\n"), 0o644)
	eventually(t, "boss idle 3", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "third request", func() bool { return len(openMerges()) == 1 })
	third := openMerges()[0]
	e.must("POST", "/agents/"+kid.ID+"/merge", nil, nil) // merged by hand meanwhile
	e.must("POST", "/feed/"+third.ID+"/answer", map[string]string{"answer": "Approve"}, nil)
	eventually(t, "nothing to merge told", func() bool { return strings.Contains(e.transcript(pv.ID), "nothing to merge") })
}

// Presets are capped by the user's kitten policy and combine with enabled_toys by union; a missing preset keeps
// the old behaviour.
func TestKittenPresets(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	// the user switched the shell off for kittens: the implementer preset must lose it
	e.must("PUT", "/toys/defaults", map[string]any{"kind": "agent", "disabled": []string{"builtin_shell", "terminal_send"}}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say impl\",\"name\":\"Impl\",\"preset\":\"implementer\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say rev\",\"name\":\"Rev\",\"preset\":\"reviewer\",\"enabled_toys\":[\"terminal_read\"]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say bad\",\"name\":\"Bad\",\"preset\":\"wizard\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say none\",\"name\":\"None\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say x\",\"name\":\"Explicit\",\"preset\":\"tester\",\"enabled_toys\":[\"terminal_send\"]}\n" +
			"tool list_toys {}"}, &pv)
	// every spawn attempt answered and list_toys too: it is the turn's last call, and the policy check at the end
	// reads its result
	e.waitOn("spawn attempts and list_toys answered", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "dropped_by_policy") && strings.Contains(tr, "unknown preset") &&
			strings.Contains(tr, "enabled_toys or preset is required") && strings.Contains(tr, "not available for kittens: terminal_send") &&
			strings.Contains(tr, `preset_note\"`)
	})
	kids := map[string]store.Agent{}
	var list []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &list)
	for _, k := range list {
		kids[k.Name] = k
	}
	if len(kids) != 2 || kids["Impl"].ID == "" || kids["Rev"].ID == "" {
		t.Fatalf("expected only Impl and Rev to be spawned: %v", kids)
	}
	enabledOf := func(k store.Agent) string {
		var s struct {
			Enabled []string `json:"enabled_toys"`
		}
		json.Unmarshal(k.Settings, &s)
		return strings.Join(s.Enabled, ",")
	}
	if got, want := enabledOf(kids["Impl"]), "builtin_edit,builtin_read,builtin_search,checkpoint,get_diff,search,task_list,task_output,task_start,task_status,task_stop"; got != want {
		t.Fatalf("implementer grants (read_manual is always on, so not listed):\n got %s\nwant %s", got, want)
	}
	if got, want := enabledOf(kids["Rev"]), "builtin_read,builtin_search,get_diff,search,terminal_read"; got != want {
		t.Fatalf("reviewer+enabled_toys grants:\n got %s\nwant %s", got, want)
	}
	if tr := e.transcript(pv.ID); !strings.Contains(tr, `granted\":`) || !strings.Contains(tr, `preset_note\"`) || !strings.Contains(tr, `dropped_by_policy\":[\"builtin_shell\"]`) {
		t.Fatalf("policy drop not reported or list_toys lacks presets:\n%s", tr)
	}
}

// report_done states what Meowstro observed (branch, HEAD, uncommitted files, changes, task exit codes) apart from
// the agent's summary, and never says "no need to review" or "verified".
func TestReportDoneEvidence(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\",\"name\":\"Quiet\",\"enabled_toys\":[]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say b\",\"name\":\"Busy\",\"enabled_toys\":[]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say c\",\"name\":\"Runner\",\"enabled_toys\":[\"task_start\"]}"}, &pv)
	byName := map[string]store.Agent{}
	eventually(t, "kids idle with worktrees", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		for _, k := range kids {
			if k.Status == "idle" && k.WorktreePath != "" {
				byName[k.Name] = k
			}
		}
		return len(byName) == 3
	})

	// Runner: a background task that exits 3, finished before the report
	e.must("POST", "/agents/"+byName["Runner"].ID+"/messages", map[string]string{"text": `tool task_start {"name":"build","command":"echo hello-task; exit 3"}`}, nil)
	eventually(t, "runner task finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(context.Background(), byName["Runner"].ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+byName["Runner"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"ran the build"}`}, nil)
	// Busy: one new file in the worktree
	if err := os.WriteFile(filepath.Join(byName["Busy"].WorktreePath, "b.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/agents/"+byName["Busy"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"wrote b"}`}, nil)
	e.must("POST", "/agents/"+byName["Quiet"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"nothing to do"}`}, nil)

	eventually(t, "purrvisor got all three reports", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Quiet finished: nothing to do") && strings.Contains(tr, "Busy finished: wrote b") && strings.Contains(tr, "Runner finished: ran the build")
	})
	tr := e.transcript(pv.ID)
	if strings.Contains(tr, "no need to review") {
		t.Fatalf("report still says no need to review:\n%s", tr)
	}
	// the zero-file report is not verified and says why, with no verdict from the empty diff
	if !strings.Contains(tr, "Verification: unverified (no checks declared") {
		t.Fatalf("zero-file report must be unverified:\n%s", tr)
	}
	quiet := "Observed: 0 files changed vs base (+0 -0); branch " + byName["Quiet"].Branch + " at "
	if !strings.Contains(tr, quiet) || !strings.Contains(tr, "0 files uncommitted") {
		t.Fatalf("quiet report lacks observed state %q:\n%s", quiet, tr)
	}
	if !strings.Contains(tr, "Observed: 1 file changed vs base (+1 -0); branch "+byName["Busy"].Branch) || !strings.Contains(tr, "1 file uncommitted") {
		t.Fatalf("busy report lacks observed changes:\n%s", tr)
	}
	if !strings.Contains(tr, "- task ") || !strings.Contains(tr, ": exit 3, started ") || strings.Contains(tr, "hello-task") {
		t.Fatalf("runner report lacks the observed task exit code, or leaks its command:\n%s", tr)
	}

	// unsupervised: the feed purr carries the same split
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo feed purr has the observed block", func() bool {
		var purrs []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		for _, it := range purrs {
			if it.AgentID == solo.ID && strings.Contains(it.Body, "solo done") && strings.Contains(it.Body, "Observed: 0 files changed vs base") {
				return !strings.Contains(it.Body, "no need to review")
			}
		}
		return false
	})
}

// A task's command can carry a secret. Evidence must never republish it, on any route: the supervisor's delivery,
// the feed, or the report_done reply.
func TestReportEvidenceNeverRepublishesCommands(t *testing.T) {
	t.Parallel()
	const secret = "SENTINEL-7f3a9c"
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\",\"name\":\"Kid\",\"enabled_toys\":[\"task_start\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && kids[0].Status == "idle" && kids[0].WorktreePath != ""
	})
	kid := kids[0]
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"probe\",\"command\":\"echo " + secret + "; exit 0\"}"}, nil)
	eventually(t, "probe finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"probe ran"}`}, nil)
	eventually(t, "purrvisor told", func() bool { return strings.Contains(e.transcript(pv.ID), "Kid finished: probe ran") })

	if tr := e.transcript(pv.ID); strings.Contains(tr, secret) || !strings.Contains(tr, "- task ") {
		t.Fatalf("supervisor delivery leaks the command or lacks the task id:\n%s", tr)
	}
	var reply string
	// the supervisor can be told before the kid's own tool reply is recorded
	eventually(t, "report_done reply recorded", func() bool {
		for _, r := range e.toolResults(kid.ID) {
			if strings.Contains(r, `"verification"`) {
				reply = r
			}
		}
		return reply != ""
	})
	if reply == "" || strings.Contains(reply, secret) || !strings.Contains(reply, `"observed"`) {
		t.Fatalf("report_done reply leaks the command or lacks observed: %q", reply)
	}

	// unsupervised: the feed purr
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"probe\",\"command\":\"echo " + secret + "; exit 0\"}"}, nil)
	eventually(t, "solo probe finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, solo.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo probe ran"}`}, nil)
	eventually(t, "solo feed purr", func() bool {
		var purrs []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		for _, it := range purrs {
			if it.AgentID == solo.ID && strings.Contains(it.Body, "solo probe ran") {
				if strings.Contains(it.Body, secret) || !strings.Contains(it.Body, "- task ") {
					t.Fatalf("feed purr leaks the command or lacks the task id:\n%s", it.Body)
				}
				return true
			}
		}
		return false
	})
}

// A Purrvisor has no project_id; push_branch/sync_upstream must use its primary project, not "".
func TestPurrvisorPushBranchUsesPrimaryProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var claude store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · push"}, &claude)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "pushy"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Pushy", "project_ids": []string{proj.ID}, "account_id": claude.ID}, &pv)
	if pv.ProjectID != "" || pv.WorktreePath == "" {
		t.Fatalf("created: %+v", pv)
	}
	if got := e.m.ProjectOf(ctx, pv); got != proj.ID {
		t.Fatalf("ProjectOf = %q, want %q", got, proj.ID)
	}
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := gitx.Run(ctx, pv.WorktreePath, "remote", "add", "origin", bare); err != nil {
		if _, err := gitx.Run(ctx, pv.WorktreePath, "remote", "set-url", "origin", bare); err != nil {
			t.Fatal(err)
		}
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool push_branch {}"}, nil)
	eventually(t, "branch pushed to origin", func() bool {
		out, _ := exec.Command("git", "-C", bare, "branch", "--list", pv.Branch).Output()
		return strings.Contains(string(out), pv.Branch)
	})
	// Full authority: push another ref to main, then force it to rewritten history.
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", pv.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("commit", "--allow-empty", "-m", "one")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main"}`}, nil)
	eventually(t, "main created", func() bool {
		out, _ := exec.Command("git", "-C", bare, "branch", "--list", "main").Output()
		return strings.Contains(string(out), "main")
	})
	run("commit", "--amend", "--allow-empty", "-m", "rewritten")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main","force":true}`}, nil)
	eventually(t, "main force-pushed", func() bool {
		out, _ := exec.Command("git", "-C", bare, "log", "-1", "--format=%s", "main").Output()
		return strings.TrimSpace(string(out)) == "rewritten"
	})
	// a stale lease is refused, a SHA ref with a matching lease works, a tag can be pushed and deleted
	head, _ := exec.Command("git", "-C", pv.WorktreePath, "rev-parse", "HEAD").Output()
	sha := strings.TrimSpace(string(head))
	run("commit", "--allow-empty", "-m", "two")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main","force":true,"expect":"0000000000000000000000000000000000000000"}`}, nil)
	eventually(t, "stale lease refused", func() bool {
		return strings.Contains(e.transcript(pv.ID), "stale info") || strings.Contains(e.transcript(pv.ID), "rejected")
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"ref":"HEAD","to":"main","expect":"` + sha + `"}`}, nil)
	eventually(t, "main moved on", func() bool {
		out, _ := exec.Command("git", "-C", bare, "log", "-1", "--format=%s", "main").Output()
		return strings.TrimSpace(string(out)) == "two"
	})
	run("tag", "v1")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"ref":"refs/tags/v1","to":"refs/tags/v1"}`}, nil)
	eventually(t, "tag pushed", func() bool {
		out, _ := exec.Command("git", "-C", bare, "tag", "--list", "v1").Output()
		return strings.Contains(string(out), "v1")
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"refs/tags/v1","delete":true}`}, nil)
	eventually(t, "tag deleted", func() bool {
		out, _ := exec.Command("git", "-C", bare, "tag", "--list", "v1").Output()
		return !strings.Contains(string(out), "v1")
	})

}
