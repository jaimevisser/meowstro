package api_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// landEnv is a Purrvisor "Boss" with kittens in project p1 whose replica has an origin remote. The origin refuses
// and records every push, so a test can prove land_work never publishes.
type landEnv struct {
	*env
	pv     store.Agent
	kids   map[string]store.Agent
	repo   string // the project's bare replica
	origin string // a bare repo registered as the replica's origin
	pushed string // marker file the origin's pre-receive hook writes
}

func newLandEnv(t *testing.T, canMerge bool, kids ...string) *landEnv {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	p, err := e.m.DB.GetProject(context.Background(), proj.ID)
	if err != nil || len(p.Replicas) == 0 || p.Replicas[0].RepoPath == "" {
		t.Fatalf("project repo path: %+v %v", p.Replicas, err)
	}
	le := &landEnv{env: e, kids: map[string]store.Agent{}, repo: p.Replicas[0].RepoPath}

	dir := t.TempDir()
	le.origin, le.pushed = filepath.Join(dir, "origin.git"), filepath.Join(dir, "pushed")
	le.git(dir, "init", "--bare", "-b", "main", le.origin)
	le.git(le.repo, "remote", "add", "origin", le.origin)
	le.git(le.repo, "push", "origin", "main")
	hook := "#!/bin/sh\ntouch '" + le.pushed + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(le.origin, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}

	var task []string
	for _, k := range kids {
		task = append(task, `tool spawn_agent {"project":"p1","task":"say hi","name":"`+k+`","enabled_toys":[]}`)
	}
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"settings": map[string]any{"can_merge": canMerge, "max_children": 5}, "task": strings.Join(task, "\n")}, &le.pv)
	for _, k := range kids {
		eventually(t, k+" spawned", func() bool {
			var all []store.Agent
			e.must("GET", "/agents?project_id="+proj.ID, nil, &all)
			for _, a := range all {
				if a.Name == k {
					e.must("GET", "/agents/"+a.ID, nil, &a)
					le.kids[k] = a
					return a.WorktreePath != ""
				}
			}
			return false
		})
	}
	eventually(t, "everyone idle", func() bool {
		for _, k := range le.kids {
			if e.status(k.ID) != "idle" {
				return false
			}
		}
		return e.status(le.pv.ID) == "idle"
	})
	return le
}

func (le *landEnv) git(dir string, args ...string) string {
	le.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		le.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes file in the kitten's worktree and commits it.
func (le *landEnv) commit(kid, file, body string) {
	le.t.Helper()
	k := le.kids[kid]
	if err := os.WriteFile(filepath.Join(k.WorktreePath, file), []byte(body), 0o644); err != nil {
		le.t.Fatal(err)
	}
	le.must("POST", "/agents/"+k.ID+"/commit", map[string]string{"message": kid + " adds " + file}, nil)
}

func (le *landEnv) main() string { return le.git(le.repo, "rev-parse", "refs/heads/main") }

func (le *landEnv) mainHas(file string) bool {
	return exec.Command("git", "-C", le.repo, "cat-file", "-e", "main:"+file).Run() == nil
}

type landReply struct {
	Status        string   `json:"status"`
	TaskID        string   `json:"task_id"`
	QueuePosition int      `json:"queue_position"`
	MergeSHA      string   `json:"merge_sha"`
	Base          string   `json:"base"`
	Check         string   `json:"check"`
	CheckReason   string   `json:"check_reason"`
	Landing       []string `json:"landing"`
	ConflictFiles []string `json:"conflict_files"`
	Warnings      []string `json:"warnings"`
	FeedID        string   `json:"feed_id"`
}

// land has Boss call land_work with args and returns the tool's reply.
func (le *landEnv) land(args string) landReply {
	le.t.Helper()
	eventually(le.t, "boss idle", func() bool { return le.status(le.pv.ID) == "idle" })
	before := len(le.toolResults(le.pv.ID))
	le.must("POST", "/agents/"+le.pv.ID+"/messages", map[string]string{"text": "tool land_work " + args}, nil)
	var r landReply
	eventually(le.t, "land_work reply", func() bool {
		rs := le.toolResults(le.pv.ID)
		return len(rs) > before && json.Unmarshal([]byte(rs[len(rs)-1]), &r) == nil && r.Status != ""
	})
	return r
}

// waitTold waits until Boss was poked with text and returns the transcript.
func (le *landEnv) waitTold(text string) string {
	le.t.Helper()
	var tr string
	eventually(le.t, "boss told "+text, func() bool { tr = le.transcript(le.pv.ID); return strings.Contains(tr, text) })
	return tr
}

// assertClean: no land worktree is left and nothing was pushed to origin (its main is where the test left it).
func (le *landEnv) assertClean(originMain string) {
	le.t.Helper()
	eventually(le.t, "land worktree removed", func() bool {
		return !strings.Contains(le.git(le.repo, "worktree", "list", "--porcelain"), "meowstro-land-")
	})
	if exists(le.pushed) {
		le.t.Fatal("land_work pushed to origin")
	}
	if got := le.git(le.origin, "rev-parse", "refs/heads/main"); got != originMain {
		le.t.Fatalf("origin main moved: %s, want %s", got, originMain)
	}
}

// Green: two kittens land together; the check runs on the merged tree as a heavy task of the Purrvisor, main is
// fast-forwarded to the reported merge commit (one --no-ff merge per kitten, with the trailer), nothing is pushed.
func TestLandWorkGreenFastForwards(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	base := le.main()
	le.commit("Kid", "a.txt", "a\n")
	le.commit("Kid2", "b.txt", "b\n")
	os.WriteFile(filepath.Join(le.kids["Kid"].WorktreePath, "loose.txt"), []byte("not committed\n"), 0o644)

	r := le.land(`{"agents":["Kid","Kid2"],"check":"test -f a.txt && test -f b.txt && echo merged-tree-ok"}`)
	if r.Status != "checking" || r.MergeSHA == "" || r.TaskID == "" || r.Base != base || len(r.Landing) != 2 {
		t.Fatalf("reply: %+v", r)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "Kid has 1 uncommitted file") {
		t.Fatalf("uncommitted work must be reported: %+v", r.Warnings)
	}
	tr := le.waitTold("land_work: landed")
	if !strings.Contains(tr, r.MergeSHA) || !strings.Contains(tr, "Not pushed to any remote") {
		t.Fatalf("outcome lacks merge sha / no-push note:\n%s", tr)
	}
	if got := le.main(); got != r.MergeSHA {
		t.Fatalf("main = %s, want merge %s", got, r.MergeSHA)
	}
	if !le.mainHas("a.txt") || !le.mainHas("b.txt") || le.mainHas("loose.txt") {
		t.Fatal("main must hold both kittens' commits and nothing uncommitted")
	}
	merges := le.git(le.repo, "log", "--merges", "--format=%s%n%b", base+"..main")
	if strings.Count(merges, "Merge agent/") != 2 || !strings.Contains(merges, "Co-Authored-By: Meowstro") {
		t.Fatalf("want two --no-ff merges with the trailer:\n%s", merges)
	}
	var task store.Task
	le.must("GET", "/tasks/"+r.TaskID, nil, &task)
	if task.AgentID != le.pv.ID || !task.Heavy || task.State != "exited" || task.AssignmentID != nil {
		t.Fatalf("check task: %+v", task)
	}
	le.assertClean(originMain)

	// landing again: nothing left
	if again := le.land(`{"agent":"Kid"}`); again.Status != "nothing_to_land" {
		t.Fatalf("second land: %+v", again)
	}
}

// Red: a failing check leaves main alone and reports the exit code and the output's tail; the default check is
// scripts/gate.sh (absent here, so it fails too).
func TestLandWorkRedLeavesMain(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	base := le.main()
	le.commit("Kid", "a.txt", "a\n")

	r := le.land(`{"agent":"Kid","check":"echo boom-red-check; exit 3"}`)
	if r.Status != "checking" {
		t.Fatalf("reply: %+v", r)
	}
	tr := le.waitTold("FAILED (exit 3)")
	if !strings.Contains(tr, "boom-red-check") || !strings.Contains(tr, "nothing landed, main untouched") {
		t.Fatalf("red outcome:\n%s", tr)
	}
	if le.main() != base || le.mainHas("a.txt") {
		t.Fatal("a red check must leave main untouched")
	}
	le.assertClean(originMain)

	d := le.land(`{"agent":"Kid"}`)
	if d.Check != "scripts/gate.sh" || d.Status != "checking" {
		t.Fatalf("default check: %+v", d)
	}
	le.waitTold("FAILED (exit 127)") // sh: scripts/gate.sh not found
	if le.main() != base {
		t.Fatal("main moved on a failed default check")
	}
	le.assertClean(originMain)
}

// Conflict: kittens that touch the same lines cannot land together; nothing runs and main stays.
func TestLandWorkConflictLeavesMain(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	base := le.main()
	le.commit("Kid", "c.txt", "one\n")
	le.commit("Kid2", "c.txt", "two\n")

	r := le.land(`{"agents":["Kid","Kid2"],"check":"true"}`)
	if r.Status != "conflict" || r.TaskID != "" || len(r.ConflictFiles) != 1 || r.ConflictFiles[0] != "c.txt" {
		t.Fatalf("reply: %+v", r)
	}
	if le.main() != base {
		t.Fatal("a conflict must leave main untouched")
	}
	var tasks []store.Task
	le.must("GET", "/agents/"+le.pv.ID+"/tasks", nil, &tasks)
	if len(tasks) != 0 {
		t.Fatalf("no check may run on a conflict: %+v", tasks)
	}
	le.assertClean(originMain)
}

// Moved main: when main moves while the check runs, the green check does not land and says re-run.
func TestLandWorkRefusesWhenMainMoved(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	le.commit("Kid", "a.txt", "a\n")
	le.commit("Kid2", "b.txt", "b\n")
	gate := filepath.Join(t.TempDir(), "go")

	r := le.land(`{"agent":"Kid","check":"while [ ! -f '` + gate + `' ]; do sleep 0.05; done"}`)
	if r.Status != "checking" {
		t.Fatalf("reply: %+v", r)
	}
	le.must("POST", "/agents/"+le.kids["Kid2"].ID+"/merge", nil, nil) // main moves under the running check
	moved := le.main()
	if moved == r.Base {
		t.Fatal("setup: main did not move")
	}
	os.WriteFile(gate, nil, 0o644)
	le.waitTold("moved during the check")
	le.waitTold("Re-run land_work")
	if le.main() != moved || le.mainHas("a.txt") {
		t.Fatal("a landing on a moved main must not touch it")
	}
	le.assertClean(originMain)
}

// landQueuedBehind lands Kid with a check that holds the node's one heavy slot until the returned release is called,
// then lands Kid2 with check2: the second landing must queue behind the first.
func (le *landEnv) landQueuedBehind(check2 string) (first, second landReply, release func()) {
	le.t.Helper()
	var slots struct {
		HeavySlots int `json:"heavy_slots"`
	}
	le.must("GET", "/node/task-slots", nil, &slots)
	if slots.HeavySlots != 1 {
		le.t.Fatalf("default heavy slots = %d, want 1", slots.HeavySlots)
	}
	gate := filepath.Join(le.t.TempDir(), "go")
	first = le.land(`{"agent":"Kid","check":"while [ ! -f '` + gate + `' ]; do sleep 0.05; done"}`)
	if first.Status != "checking" {
		le.t.Fatalf("first reply: %+v", first)
	}
	second = le.land(`{"agent":"Kid2","check":"` + check2 + `"}`)
	if second.Status != "queued" || second.QueuePosition != 1 || second.TaskID == "" || second.Base != first.Base {
		le.t.Fatalf("second landing must queue behind the first: %+v", second)
	}
	var task store.Task
	le.must("GET", "/tasks/"+second.TaskID, nil, &task)
	if task.State != "queued" || task.QueuePos != 1 || !task.Heavy {
		le.t.Fatalf("second check task: %+v", task)
	}
	return first, second, func() { os.WriteFile(gate, nil, 0o644) }
}

// Two landings at once share the node's one heavy slot (the default): the second answers queued (position 1), its
// check starts only after the first landed, and it is re-merged onto the moved main first, so it lands without a
// re-run. Its check sees both kittens' files, which only the re-merged tree has.
func TestLandWorkQueuesAndRemergesOnMovedMain(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	le.commit("Kid", "a.txt", "a\n")
	le.commit("Kid2", "b.txt", "b\n")

	first, second, release := le.landQueuedBehind("test -f a.txt && test -f b.txt")
	release()
	le.waitTold("land_work: landed Kid (")
	tr := le.waitTold("land_work: landed Kid2 (")
	if !strings.Contains(tr, "re-merged onto main at start") {
		t.Fatalf("the second landing must say it was re-merged:\n%s", tr)
	}
	if !le.mainHas("a.txt") || !le.mainHas("b.txt") {
		t.Fatal("main must hold both landings")
	}
	if got := le.git(le.repo, "rev-parse", "main^1"); got != first.MergeSHA {
		t.Fatalf("the second merge must sit on the first landing %s, got parent %s", first.MergeSHA, got)
	}
	if le.main() == second.MergeSHA {
		t.Fatal("the second landing must land a new merge, not the one made on the old main")
	}
	var t1, t2 store.Task
	le.must("GET", "/tasks/"+first.TaskID, nil, &t1)
	le.must("GET", "/tasks/"+second.TaskID, nil, &t2)
	if t2.State != "exited" || t1.EndedAt == 0 || t2.StartedAt < t1.EndedAt {
		t.Fatalf("the second check must run after the first: first %+v second %+v", t1, t2)
	}
	le.assertClean(originMain)
}

// A queued landing that conflicts with the landing ahead of it is reported as a conflict when it starts: no check
// runs and main stays at the first landing.
func TestLandWorkQueuedRemergeConflict(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	le.commit("Kid", "c.txt", "one\n")
	le.commit("Kid2", "c.txt", "two\n")

	first, second, release := le.landQueuedBehind("true")
	release()
	le.waitTold("land_work: landed Kid (")
	tr := le.waitTold("conflicts in c.txt")
	if !strings.Contains(tr, "nothing landed, main untouched, no check ran") {
		t.Fatalf("conflict outcome:\n%s", tr)
	}
	if le.main() != first.MergeSHA {
		t.Fatal("a conflicting queued landing must leave main at the first landing")
	}
	var task store.Task
	le.must("GET", "/tasks/"+second.TaskID, nil, &task)
	if task.State != "failed" {
		t.Fatalf("second check task: %+v", task)
	}
	if strings.Contains(le.transcript(le.pv.ID), "failed to start") {
		t.Fatal("the conflict must be told once, not as a failed start too")
	}
	le.assertClean(originMain)
}

// A queued landing without an explicit check chooses it again from its re-merged diff: part of the branch (its
// backend commit) landed ahead of it, so only the frontend change is left and the full gate becomes the frontend one.
func TestLandWorkQueuedRechoosesCheck(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid")
	wt := le.kids["Kid"].WorktreePath
	os.MkdirAll(filepath.Join(wt, "backend"), 0o755)
	os.MkdirAll(filepath.Join(wt, "frontend"), 0o755)
	le.commit("Kid", "backend/b.txt", "b\n")
	le.git(le.repo, "branch", "part", le.kids["Kid"].Branch)
	le.commit("Kid", "frontend/f.txt", "f\n")

	gate := filepath.Join(t.TempDir(), "go")
	first := le.land(`{"agents":["part"],"check":"while [ ! -f '` + gate + `' ]; do sleep 0.05; done"}`)
	if first.Status != "checking" {
		t.Fatalf("first reply: %+v", first)
	}
	second := le.land(`{"agent":"Kid"}`)
	if second.Status != "queued" || second.Check != "scripts/gate.sh" {
		t.Fatalf("second reply (both sides: full gate): %+v", second)
	}
	os.WriteFile(gate, nil, 0o644)
	le.waitTold("land_work: landed part")
	if tr := le.waitTold("FAILED (exit 127)"); !strings.Contains(tr, "scripts/gate.sh frontend") { // the test repo has no gate script
		t.Fatalf("the outcome must name the re-chosen check:\n%s", tr)
	}
	var task store.Task
	le.must("GET", "/tasks/"+second.TaskID, nil, &task)
	if task.Command != "scripts/gate.sh frontend" {
		t.Fatalf("task command = %q, want the re-chosen frontend gate", task.Command)
	}
}

// Without can_merge the user approves first (a land hairball naming every agent and the check); approval runs
// the gated landing.
func TestLandWorkNeedsApprovalWithoutCanMerge(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, false, "Kid")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	base := le.main()
	le.commit("Kid", "a.txt", "a\n")

	r := le.land(`{"agent":"Kid","check":"test -f a.txt"}`)
	if r.Status != "needs_user_approval" || r.FeedID == "" {
		t.Fatalf("reply: %+v", r)
	}
	var open []store.FeedItem
	le.must("GET", "/feed?state=open", nil, &open)
	var f store.FeedItem
	for _, x := range open {
		if x.ID == r.FeedID {
			f = x
		}
	}
	if !strings.Contains(string(f.DiffRef), `"action":"land"`) || !strings.Contains(string(f.DiffRef), `"check":"test -f a.txt"`) {
		t.Fatalf("land request: %s", f.DiffRef)
	}
	if again := le.land(`{"agent":"Kid","check":"test -f a.txt"}`); again.FeedID != r.FeedID {
		t.Fatalf("a repeated call must return the open request: %+v", again)
	}
	if le.main() != base {
		t.Fatal("landed before approval")
	}
	le.must("POST", "/feed/"+r.FeedID+"/answer", map[string]string{"answer": "Approve"}, nil)
	le.waitTold("land_work: landed")
	if !le.mainHas("a.txt") {
		t.Fatal("approved landing did not reach main")
	}
	le.assertClean(originMain)
}

// spawn_agent defaults the checks of a code assignment without checks to the project's scripts/gate.sh, narrowed
// to a side when the scope names one; other kinds and declared checks are left alone. The brief says to run the
// command exactly.
func TestSpawnDefaultsCodeChecksToGate(t *testing.T) {
	slowTest(t)
	t.Parallel()
	le := newLandEnv(t, true, "Kid")
	os.MkdirAll(filepath.Join(le.kids["Kid"].WorktreePath, "scripts"), 0o755)
	le.commit("Kid", "scripts/gate.sh", "#!/bin/sh\n# usage: gate.sh [all|backend|frontend]\n")
	le.must("POST", "/agents/"+le.kids["Kid"].ID+"/merge", nil, nil)

	spawn := func(name, assignment string) string {
		t.Helper()
		eventually(t, "boss idle", func() bool { return le.status(le.pv.ID) == "idle" })
		before := len(le.toolResults(le.pv.ID))
		le.must("POST", "/agents/"+le.pv.ID+"/messages", map[string]string{"text": `tool spawn_agent {"project":"p1","task":"say hi","name":"` + name + `","enabled_toys":[],"assignment":` + assignment + `}`}, nil)
		var out string
		eventually(t, name+" spawned", func() bool {
			rs := le.toolResults(le.pv.ID)
			if len(rs) > before {
				out = rs[len(rs)-1]
			}
			return out != ""
		})
		return out
	}
	if r := spawn("Back", `{"goal":"fix the api","kind":"code","scope":"backend/internal/api"}`); !strings.Contains(r, `"default_check":"scripts/gate.sh backend`) {
		t.Fatalf("backend scope: %s", r)
	}
	if r := spawn("Both", `{"goal":"docs and code","scope":"docs, backend and frontend"}`); !strings.Contains(r, `"default_check":"scripts/gate.sh (`) {
		t.Fatalf("mixed scope: %s", r)
	}
	if r := spawn("Rev", `{"goal":"review","kind":"review"}`); strings.Contains(r, "default_check") {
		t.Fatalf("review got a default check: %s", r)
	}
	if r := spawn("Own", `{"goal":"x","checks":[{"command":"make test"}]}`); strings.Contains(r, "default_check") {
		t.Fatalf("declared checks were replaced: %s", r)
	}
	var back store.Agent
	var all []store.Agent
	le.must("GET", "/agents", nil, &all)
	for _, a := range all {
		if a.Name == "Back" {
			back = a
		}
	}
	tr := ""
	eventually(t, "Back briefed", func() bool { tr = le.transcript(back.ID); return strings.Contains(tr, "gate: scripts/gate.sh backend") })
	if !strings.Contains(tr, "piping it through tee, tail or grep") {
		t.Fatalf("brief must say to run the check exactly:\n%s", tr)
	}
}

// A plain branch name (no agent) lands from the Purrvisor's primary project; a name that is neither a child nor a
// branch is refused. Without can_merge a branch-only landing is asked as a question carrying the land request.
func TestLandWorkPlainBranch(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid")
	originMain := le.git(le.origin, "rev-parse", "refs/heads/main")
	le.commit("Kid", "topic.txt", "t\n")
	le.git(le.repo, "branch", "topic/x", le.kids["Kid"].Branch)

	r := le.land(`{"agents":["topic/x"],"check":"test -f topic.txt"}`)
	if r.Status != "checking" || len(r.Landing) != 1 || r.Landing[0] != "topic/x" {
		t.Fatalf("reply: %+v", r)
	}
	le.waitTold("land_work: landed topic/x")
	if le.main() != r.MergeSHA || !le.mainHas("topic.txt") {
		t.Fatal("the branch did not land")
	}
	if !strings.Contains(le.git(le.repo, "log", "-1", "--format=%B", "main"), "Merge topic/x\n") {
		t.Fatal("merge message must name the branch")
	}
	le.assertClean(originMain)

	eventually(t, "boss idle", func() bool { return le.status(le.pv.ID) == "idle" })
	le.must("POST", "/agents/"+le.pv.ID+"/messages", map[string]string{"text": `tool land_work {"agents":["nope-nothing"]}`}, nil)
	le.waitTold(`no child agent or branch named`)
}

func TestLandWorkPlainBranchApproval(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, false, "Kid")
	le.commit("Kid", "topic.txt", "t\n")
	le.git(le.repo, "branch", "topic/y", le.kids["Kid"].Branch)
	r := le.land(`{"agents":["topic/y"],"check":"true"}`)
	if r.Status != "needs_user_approval" {
		t.Fatalf("reply: %+v", r)
	}
	var open []store.FeedItem
	le.must("GET", "/feed?state=open", nil, &open)
	var f store.FeedItem
	for _, x := range open {
		if x.ID == r.FeedID {
			f = x
		}
	}
	if f.Kind != "question" || f.AgentID != le.pv.ID || !strings.Contains(string(f.DiffRef), `"branches":["topic/y"]`) {
		t.Fatalf("branch land request: %+v %s", f, f.DiffRef)
	}
	le.must("POST", "/feed/"+r.FeedID+"/answer", map[string]string{"answer": "Approve"}, nil)
	le.waitTold("land_work: landed topic/y")
	if !le.mainHas("topic.txt") {
		t.Fatal("approved branch landing did not reach main")
	}
}

// With no check named, land_work picks it from the merged diff: a frontend-only branch runs
// "scripts/gate.sh frontend" (a stub on main that records its arguments) and says why.
func TestLandWorkChoosesFrontendCheck(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid")
	clone := filepath.Join(t.TempDir(), "clone")
	le.git(filepath.Dir(clone), "clone", "-b", "main", le.repo, clone)
	if err := os.MkdirAll(filepath.Join(clone, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\necho \"gate-args:$*\"\n"
	if err := os.WriteFile(filepath.Join(clone, "scripts", "gate.sh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	le.git(clone, "add", ".")
	le.git(clone, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-m", "add gate stub")
	le.git(clone, "push", "origin", "main")

	k := le.kids["Kid"]
	le.git(k.WorktreePath, "merge", "main")
	if err := os.MkdirAll(filepath.Join(k.WorktreePath, "frontend", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(k.WorktreePath, "frontend", "lib", "a.dart"), []byte("//\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	le.must("POST", "/agents/"+k.ID+"/commit", map[string]string{"message": "frontend only"}, nil)

	r := le.land(`{"agents":["Kid"]}`)
	if r.Status != "checking" || r.Check != "scripts/gate.sh frontend" || !strings.Contains(r.CheckReason, "frontend") {
		t.Fatalf("reply: %+v", r)
	}
	tr := le.waitTold("land_work: landed")
	if !strings.Contains(tr, "scripts/gate.sh frontend") || !strings.Contains(tr, "chosen: "+r.CheckReason) {
		t.Fatalf("outcome must name the check and why:\n%s", tr)
	}
	var out string
	eventually(t, "check output", func() bool {
		var o struct{ Output string }
		le.must("GET", "/tasks/"+r.TaskID+"/output", nil, &o)
		out = o.Output
		return strings.Contains(out, "gate-args:frontend")
	})
}

// reuseTask records a finished check task the way the node does (task row), on the given head.
func (le *landEnv) reuseTask(command, head string, exit, dirtyStart, dirtyEnd int) string {
	le.t.Helper()
	return le.reuseTaskIn(le.m.CheckRoot(le.pv), command, head, exit, dirtyStart, dirtyEnd)
}

// reuseTaskIn is reuseTask with an explicit cwd.
func (le *landEnv) reuseTaskIn(cwd, command, head string, exit, dirtyStart, dirtyEnd int) string {
	le.t.Helper()
	ctx := context.Background()
	tk, err := le.m.DB.CreateTask(ctx, store.Task{AgentID: le.pv.ID, Name: "gate", Command: command, Cwd: cwd, HeadStart: head, DirtyStart: dirtyStart})
	if err != nil {
		le.t.Fatal(err)
	}
	le.m.DB.SetTaskEndRevision(ctx, tk.ID, head, dirtyEnd)
	le.m.DB.FinishTask(ctx, tk.ID, "exited", &exit)
	return tk.ID
}

// A green check the node already recorded on a tree identical to the merge's is reused: main fast-forwards at once,
// no check task starts, and the note names the task. Misses (other tree, dirty, red, other command, narrower gate)
// and fresh:true run the check.
func TestLandWorkReusesGreenGateOnIdenticalTree(t *testing.T) {
	t.Parallel()
	le := newLandEnv(t, true, "Kid", "Kid2", "Kid3", "Kid4")
	// tip merges main into the kitten first (as a kitten does before its full gate), so its tree is the merge's.
	tip := func(k string) string {
		le.git(le.kids[k].WorktreePath, "-c", "user.name=t", "-c", "user.email=t@t", "merge", "--no-edit", "main")
		return le.git(le.kids[k].WorktreePath, "rev-parse", "HEAD")
	}
	const check = "echo reuse-check"

	// hit: Kid's tip tree equals the --no-ff merge tree (main has not moved)
	le.commit("Kid", "a.txt", "a\n")
	id := le.reuseTask(check, tip("Kid"), 0, 0, 0)
	r := le.land(`{"agents":["Kid"],"check":"` + check + `"}`)
	if r.Status != "landed" || r.TaskID != "" || r.MergeSHA == "" || le.main() != r.MergeSHA || !le.mainHas("a.txt") {
		t.Fatalf("reuse hit: %+v", r)
	}
	var raw struct{ Note string }
	eventually(t, "reply note", func() bool {
		rs := le.toolResults(le.pv.ID)
		return json.Unmarshal([]byte(rs[len(rs)-1]), &raw) == nil && raw.Note != ""
	})
	if !strings.Contains(raw.Note, "check reused: task "+id+" passed "+check+" on an identical tree") {
		t.Fatalf("note: %s", raw.Note)
	}

	// the full gate covers a narrower chosen check
	le.commit("Kid2", "b.txt", "b\n")
	le.reuseTask("scripts/gate.sh", tip("Kid2"), 0, 0, 0)
	if r := le.land(`{"agents":["Kid2"],"check":"echo other"}`); r.Status != "landed" {
		t.Fatalf("full gate must cover a narrower check: %+v", r)
	}

	// misses: each needs a real run ("checking")
	le.commit("Kid3", "c.txt", "c\n")
	le.reuseTask(check, tip("Kid3"), 1, 0, 0) // red
	le.reuseTask(check, tip("Kid3"), 0, 1, 1) // dirty
	le.reuseTask("echo other", tip("Kid3"), 0, 0, 0)
	le.reuseTask("scripts/gate.sh backend", tip("Kid3"), 0, 0, 0)                          // narrower gate does not cover a different check
	le.reuseTask(check, tip("Kid"), 0, 0, 0)                                               // a different tree
	le.reuseTaskIn(filepath.Join(le.m.CheckRoot(le.pv), "x"), check, tip("Kid3"), 0, 0, 0) // subdirectory cwd: forgeable
	le.reuseTaskIn(le.repo, check, tip("Kid3"), 0, 0, 0)                                   // a land check runs in the temp worktree
	if r := le.land(`{"agents":["Kid3"],"check":"` + check + `"}`); r.Status != "checking" {
		t.Fatalf("miss must run the check: %+v", r)
	}
	le.waitTold("land_work: landed")

	// fresh forces a run even on a hit
	le.commit("Kid4", "d.txt", "d\n")
	le.reuseTask(check, tip("Kid4"), 0, 0, 0)
	if r := le.land(`{"agents":["Kid4"],"check":"` + check + `","fresh":true}`); r.Status != "checking" {
		t.Fatalf("fresh must run the check: %+v", r)
	}
}
