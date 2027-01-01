package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Two-node tests of stage 3 (docs/sync.md): owned data (cat transcripts) replicates read-only, blobs by sha256,
// project repos as git bundles.

func (e *env) spawnCat(projectID, accountID, name, task string) store.Agent {
	e.t.Helper()
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": name, "project_ids": []string{projectID}, "account_id": accountID, "task": task}, &ag)
	// done = its first turn answered and over (status idle alone reads before the queued turn has started)
	e.waitOn(name+" done", func() bool { return strings.Contains(e.transcript(ag.ID), "assistant: ") && e.settled(ag.ID) })
	return ag
}

func (e *env) messageIDs(agentID string) []string {
	var ms []store.Message
	e.must("GET", "/agents/"+agentID+"/messages", nil, &ms)
	var out []string
	for _, m := range ms {
		out = append(out, m.ID+"#"+string(rune('0'+m.Seq%10)))
	}
	return out
}

type apiErr struct {
	Error struct {
		Code         string `json:"code"`
		Message      string `json:"message"`
		OwnerNode    string `json:"owner_node"`
		OwnerName    string `json:"owner_name"`
		OwnerOffline bool   `json:"owner_offline"`
		Reason       string `json:"reason"`
		Since        int64  `json:"since"`
		Epoch        int    `json:"epoch"`
	}
}

func (e *env) code(method, path string, body any) (int, apiErr) {
	e.t.Helper()
	var out apiErr
	c := e.do(method, path, body, &out)
	return c, out
}

func TestOwnedCatHistoryReplicatesAndIsReadOnly(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	cat := a.spawnCat(proj.ID, acc.ID, "Biscuit", "say hello from A")

	if st := b.syncRun(); len(st.Parked) != 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status: %+v", st)
	}
	// the transcript is identical (ids and seq) and the cat is a replica owned by A
	var got store.Agent
	b.must("GET", "/agents/"+cat.ID, nil, &got)
	if !got.Replica || got.NodeID != a.m.NodeID || got.Name != "Biscuit" || got.Status != "idle" {
		t.Fatalf("replica view: %+v", got)
	}
	if ga, gb := strings.Join(a.messageIDs(cat.ID), ","), strings.Join(b.messageIDs(cat.ID), ","); ga != gb || !strings.Contains(b.transcript(cat.ID), "hello from A") {
		t.Fatalf("transcripts differ:\nA %s\nB %s", ga, gb)
	}
	var mine store.Agent
	a.must("GET", "/agents/"+cat.ID, nil, &mine)
	if mine.Replica {
		t.Fatal("the owner sees its own cat as a replica")
	}
	// with the owner out of reach, the replica is read-only: every write answers 409 replica, owner offline (while
	// A is reachable they are forwarded to it, see forward_e2e_test.go)
	b.block(a)
	for _, c := range []struct{ method, path string }{
		{"POST", "/agents/" + cat.ID + "/messages"}, {"PATCH", "/agents/" + cat.ID}, {"DELETE", "/agents/" + cat.ID},
		{"POST", "/agents/" + cat.ID + "/cancel"}, {"POST", "/agents/" + cat.ID + "/commit"}, {"POST", "/agents/" + cat.ID + "/merge"},
		{"POST", "/agents/" + cat.ID + "/project"},
	} {
		code, er := b.code(c.method, c.path, map[string]any{"text": "hi", "name": "x", "project_id": proj.ID})
		if code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID || !er.Error.OwnerOffline || er.Error.Reason != "no_route" {
			t.Fatalf("%s %s on a replica: %d %+v", c.method, c.path, code, er)
		}
	}
	// a boop names its cat in the body (agentBody): not forwarded before slice F3
	if code, er := b.code("POST", "/boops", map[string]any{"agent_id": cat.ID, "name": "b", "prompt": "x", "config": map[string]any{"kind": "daily", "time": "09:00"}}); code != 409 || er.Error.Code != "replica" || er.Error.OwnerOffline {
		t.Fatalf("a boop on a replica cat: %d %+v", code, er)
	}
	if b.count(`SELECT COUNT(*) FROM message WHERE content LIKE '%hi%' AND role='user'`) != 0 {
		t.Fatal("a write got through to the replica")
	}
	// nothing was queued locally for a replica cat: B never ran it
	if n := b.count(`SELECT COUNT(*) FROM oplog WHERE origin=? AND tbl<>'project_replica'`, b.m.NodeID); n != 0 { // (B's own repo replica row is its own)
		t.Fatalf("B wrote %d own ops", n)
	}
	// internal paths (boops, MCP pokes, resumes) cannot start a replica either
	before := b.count(`SELECT COUNT(*) FROM message`)
	b.m.Poke(cat.ID, "wake up")
	if err := b.m.Send(context.Background(), cat.ID, "hello?", "user"); err == nil {
		t.Fatal("Send on a replica succeeded")
	}
	if b.count(`SELECT COUNT(*) FROM message`) != before || b.status(cat.ID) != "idle" {
		t.Fatal("a replica cat ran on the replica node")
	}
	b.unblock(a)
	// the owner can still be talked to, and the new turn replicates
	a.must("POST", "/agents/"+cat.ID+"/messages", map[string]any{"text": "say second turn"}, nil)
	a.waitOn("second turn", func() bool {
		return strings.Contains(a.transcript(cat.ID), "second turn") && a.settled(cat.ID)
	})
	b.syncRun()
	if strings.Join(a.messageIDs(cat.ID), ",") != strings.Join(b.messageIDs(cat.ID), ",") {
		t.Fatal("transcripts differ after the second turn")
	}
	// A goes away: B still serves the whole history, marked as a replica
	a.stop()
	if tr := b.transcript(cat.ID); !strings.Contains(tr, "hello from A") || !strings.Contains(tr, "second turn") {
		t.Fatalf("history not available with the owner offline:\n%s", tr)
	}
	var list []store.Agent
	b.must("GET", "/agents", nil, &list)
	if len(list) != 1 || !list[0].Replica {
		t.Fatalf("agent list on B: %+v", list)
	}
}

func TestOwnedOfflineNodeCatchesUpOnCatHistory(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	cat := a.spawnCat(proj.ID, acc.ID, "Biscuit", "say one")
	b.syncRun()
	b.stop()
	for _, w := range []string{"two", "three", "four"} {
		a.must("POST", "/agents/"+cat.ID+"/messages", map[string]any{"text": "say " + w}, nil)
		a.waitDelivered(cat.ID, "say "+w) // the turn is over: B must not sync a transcript that is still growing
	}
	cat2 := a.spawnCat(proj.ID, acc.ID, "Mochi", "say other")
	b.start()
	b.syncRun()
	for _, id := range []string{cat.ID, cat2.ID} {
		if strings.Join(a.messageIDs(id), ",") != strings.Join(b.messageIDs(id), ",") || b.count(`SELECT COUNT(*) FROM message m JOIN session s ON s.id=m.session_id WHERE s.agent_id=?`, id) == 0 {
			t.Fatalf("B did not catch up on %s", id)
		}
	}
	if b.count(`SELECT COUNT(*) FROM turn_usage`) != a.count(`SELECT COUNT(*) FROM turn_usage`) {
		t.Fatal("turn usage differs")
	}
	// a replicated cat never fires boops or runs on B: its boop stays dormant there
	a.must("POST", "/boops", map[string]any{"agent_id": cat.ID, "name": "tick", "prompt": "ping", "config": map[string]any{"kind": "daily", "time": "09:00"}}, nil)
	b.syncRun()
	if b.count(`SELECT COUNT(*) FROM boop`) != 1 {
		t.Fatal("the boop did not replicate")
	}
	b.block(a) // reachable, the fire would be forwarded to A
	if code, er := b.code("POST", "/boops/"+firstBoop(b)+"/fire", nil); code != 409 || er.Error.Code != "replica" || !er.Error.OwnerOffline {
		t.Fatalf("fire on a replica boop: %d %+v", code, er)
	}
}

func firstBoop(e *env) string {
	var id string
	e.m.DB.QueryRowContext(context.Background(), `SELECT id FROM boop LIMIT 1`).Scan(&id)
	return id
}

func TestOwnedBlobsFetchedBySHA(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	img := bytes.Repeat([]byte("PNG-BYTES-"), 100)
	id := a.upload("image/png", img)
	b.syncRun() // the background fetcher runs after the ops round
	eventually(t, "blob fetched in the background", func() bool {
		return b.count(`SELECT COUNT(*) FROM attachment WHERE id=? AND blob_state='local' AND size=?`, id, len(img)) == 1
	})
	get := func(e *env, id string) (int, []byte) {
		req, _ := http.NewRequest("GET", e.url+"/api/v1/attachments/"+id, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	if code, body := get(b, id); code != 200 || !bytes.Equal(body, img) {
		t.Fatalf("attachment on B: %d (%d bytes)", code, len(body))
	}
	// a blob nobody holds (the owner is offline, or no peer has that sha) is "not available", and stays remote
	b.sql(`INSERT INTO attachment(id,mime,sha256,data,created_at,size,blob_state) VALUES('REMOTE2','image/png',?,x'',1,5,'remote')`, strings.Repeat("a", 64))
	if code, _ := get(b, "REMOTE2"); code != 404 {
		t.Fatalf("an unavailable blob answered %d, want 404", code)
	}
	a.stop()
	if code, _ := get(b, "REMOTE2"); code != 404 {
		t.Fatalf("with the owner offline: %d, want 404", code)
	}
	if b.count(`SELECT COUNT(*) FROM attachment WHERE id='REMOTE2' AND blob_state='remote'`) != 1 {
		t.Fatal("a missing blob was marked local")
	}
}

// gitIn runs git in dir and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *env) repoOf(projectID string) string {
	e.t.Helper()
	var p string
	e.m.DB.QueryRowContext(context.Background(), `SELECT repo_path FROM project_replica WHERE project_id=? AND node_id=?`, projectID, e.m.NodeID).Scan(&p)
	return p
}

func TestOwnedRepoReplicaClonesAndFollows(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "shared-repo"}, &proj)
	// a commit in A's replica (through a scratch clone)
	work := filepath.Join(t.TempDir(), "w")
	gitIn(t, t.TempDir(), "clone", a.repoOf(proj.ID), work)
	os.WriteFile(filepath.Join(work, "hello.txt"), []byte("hi\n"), 0o644)
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-m", "first")
	gitIn(t, work, "push", "origin", "HEAD:main")
	if b.repoOf(proj.ID) != "" {
		t.Fatal("B has a repo before syncing")
	}
	if st := b.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked: %v", st.Parked)
	}
	a.syncRun() // A pulls B's replica row
	repoB := b.repoOf(proj.ID)
	if repoB == "" {
		t.Fatal("B did not create its replica")
	}
	if got := gitIn(t, repoB, "show", "main:hello.txt"); got != "hi" {
		t.Fatalf("replica content %q", got)
	}
	// the replica rows of both nodes are visible, and B's row carries no path of A's
	pr, _ := b.projectJSON(proj.ID)
	if len(pr.Replicas) != 2 {
		t.Fatalf("replicas on B: %+v", pr.Replicas)
	}
	if a.count(`SELECT COUNT(*) FROM project_replica WHERE project_id=? AND node_id=? AND repo_path<>''`, proj.ID, b.m.NodeID) != 1 {
		// B's row reached A (with an empty path), but A must not hold a path for it
		if a.count(`SELECT COUNT(*) FROM project_replica WHERE project_id=? AND node_id=? AND repo_path=''`, proj.ID, b.m.NodeID) != 1 {
			t.Fatal("B's replica row did not reach A")
		}
	}
	if a.count(`SELECT COUNT(*) FROM project_replica WHERE project_id=? AND node_id=? AND repo_path=?`, proj.ID, b.m.NodeID, repoB) != 0 {
		t.Fatal("B's repo path leaked to A")
	}
	// a later commit on A reaches B fast-forward only
	os.WriteFile(filepath.Join(work, "more.txt"), []byte("more\n"), 0o644)
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-m", "second")
	gitIn(t, work, "push", "origin", "HEAD:main")
	b.syncRun()
	if got := gitIn(t, repoB, "show", "main:more.txt"); got != "more" {
		t.Fatalf("replica did not follow: %q", got)
	}
	// B diverges locally; A moves on: B's branch is left alone and the status says so
	wb := filepath.Join(t.TempDir(), "wb")
	gitIn(t, t.TempDir(), "clone", repoB, wb)
	os.WriteFile(filepath.Join(wb, "b-only.txt"), []byte("b\n"), 0o644)
	gitIn(t, wb, "add", ".")
	gitIn(t, wb, "commit", "-m", "b local")
	gitIn(t, wb, "push", "origin", "HEAD:main")
	os.WriteFile(filepath.Join(work, "a-only.txt"), []byte("a\n"), 0o644)
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-m", "a local")
	gitIn(t, work, "push", "origin", "HEAD:main")
	b.syncRun()
	if gitIn(t, repoB, "log", "--format=%s", "-1", "main") != "b local" {
		t.Fatal("a diverged local branch was moved")
	}
	var st struct {
		Repos []struct {
			Name     string   `json:"name"`
			Diverged []string `json:"diverged"`
		} `json:"repos"`
	}
	b.must("GET", "/sync/status", nil, &st)
	if len(st.Repos) != 1 || st.Repos[0].Name != "shared-repo" || len(st.Repos[0].Diverged) != 1 || st.Repos[0].Diverged[0] != "main" {
		t.Fatalf("status repos: %+v", st.Repos)
	}
	_ = json.Marshal
}

func TestSyncHistoryDaysSetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var out struct {
		HistoryDays int `json:"history_days"`
	}
	e.must("GET", "/settings/sync", nil, &out)
	if out.HistoryDays != 0 {
		t.Fatalf("default %d", out.HistoryDays)
	}
	e.must("PUT", "/settings/sync", map[string]int{"history_days": 30}, &out)
	if out.HistoryDays != 30 {
		t.Fatalf("%+v", out)
	}
	if code := e.do("PUT", "/settings/sync", map[string]int{"history_days": -1}, nil); code != 400 {
		t.Fatalf("negative: %d", code)
	}
}
