package core

import (
	"context"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"os"
	"path/filepath"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// DefaultLandCheck is the check land_work runs when the caller names none.
const DefaultLandCheck = "scripts/gate.sh"

// LandSpec asks to land cats' branches and plain branches together (agents first, then branches, each in the given
// order), gated by Check (DefaultLandCheck when empty). ProjectID names the project of plain branches when no agent
// gives it; empty means the requester's primary project.
type LandSpec struct {
	AgentIDs  []string
	Branches  []string
	ProjectID string
	Check     string
	Fresh     bool // always run the check: do not reuse a gate the node already passed on an identical tree
}

// LandResult is what StartLand reports at once. The check's outcome arrives later as a poke to the requester.
// Status: landed (a green check on an identical tree was reused, nothing ran), checking (the check task runs), queued (it waits for a heavy slot, QueuePosition is its 1-based place),
// conflict (nothing started) or nothing_to_land.
type LandResult struct {
	Status        string   `json:"status"`
	TaskID        string   `json:"task_id,omitempty"`
	QueuePosition int      `json:"queue_position,omitempty"`
	MergeSHA      string   `json:"merge_sha,omitempty"`
	Branch        string   `json:"branch"`
	Base          string   `json:"base"`
	Check         string   `json:"check"`
	CheckReason   string   `json:"check_reason"` // "explicit check", or why land_work chose Check from the merged diff
	Landing       []string `json:"landing"`
	Skipped       []string `json:"skipped,omitempty"`
	Conflict      string   `json:"conflict,omitempty"`
	ConflictFiles []string `json:"conflict_files,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	Note          string   `json:"note"`
}

// landRun is a gated landing whose check task is queued or runs; prepareLand re-merges it when it starts, finishLand
// acts on its end. Everything needed to redo the merge is here (repo, items by commit sha), so the check could run
// anywhere that has the merge commit: a later change may place a queued landing on an idle paired worker at start.
type landRun struct {
	requester string // agent id told the outcome
	repo      string // the bare replica
	tmp, wt   string // temporary directory and the detached worktree in it
	branch    string // default branch
	base      string // default branch sha the merge was made on
	merge     string // merge commit sha
	check     string
	items     []landItem    // what is being landed, in merge order
	reason    string        // why check was chosen
	chosen    bool          // check was chosen from the merged diff (no explicit check): re-chosen after a re-merge
	agents    []store.Agent // the cats among what landed (told on success)
	labels    []string      // "Name (branch)" or the plain branch
	movedFrom string        // the base it was first merged on, when prepareLand re-merged it onto a moved branch
	abort     string        // set by prepareLand when the landing could not go on: finishLand tells this instead
}

// landItem is one branch of a landing, pinned to the commit merged when land_work was called.
type landItem struct {
	a     *store.Agent // nil for a plain branch
	tip   string       // commit merged
	msg   string       // merge commit message
	label string
}

// setItems sets what lands and derives the labels and cats from it.
func (r *landRun) setItems(items []landItem) {
	r.items, r.agents, r.labels = items, nil, nil
	for _, it := range items {
		r.labels = append(r.labels, it.label)
		if it.a != nil {
			r.agents = append(r.agents, *it.a)
		}
	}
}

// StartLand merges the cats' branches, each with --no-ff, onto the default branch in a temporary detached worktree
// of the bare replica and starts check there as a heavy background task of requester. Only when the check exits 0
// and the default branch still points at the merge's base does finishLand fast-forward it to the merge commit
// (compare-and-swap). Nothing is ever pushed to a remote. A conflict reports the conflicting files and touches nothing.
// Only committed work lands: a cat's uncommitted files are reported as a warning, not committed for it.
func (m *Manager) StartLand(ctx context.Context, requester store.Agent, spec LandSpec) (LandResult, error) {
	check := strings.TrimSpace(spec.Check)
	res := LandResult{Check: check, Landing: []string{}}
	if check != "" {
		res.CheckReason = "explicit check"
	}
	if len(spec.AgentIDs) == 0 && len(spec.Branches) == 0 {
		return res, badf("name at least one agent or branch to land")
	}
	type item struct {
		a      *store.Agent // nil for a plain branch
		branch string
		path   string // the cat's worktree ("" for a plain branch)
		label  string
		tip    string // the branch's commit, resolved below
	}
	var items []item
	seen := map[string]bool{}
	projectID := ""
	for _, id := range spec.AgentIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		a, err := m.DB.GetAgent(ctx, id)
		if err != nil {
			return res, err
		}
		wt, err := m.worktreeOf(ctx, id)
		if err != nil {
			return res, badf("%s has no worktree on this node", a.Name)
		}
		if projectID != "" && wt.ProjectID != projectID {
			return res, badf("%s works in another project: land agents of one project together", a.Name)
		}
		projectID = wt.ProjectID
		items = append(items, item{a: &a, branch: wt.Branch, path: wt.Path, label: a.Name + " (" + wt.Branch + ")"})
	}
	if len(spec.Branches) > 0 {
		pid := spec.ProjectID
		if pid == "" {
			pid = primaryProject(requester)
		}
		if projectID == "" {
			projectID = pid
		} else if spec.ProjectID != "" && spec.ProjectID != projectID {
			return res, badf("the branches and the agents must be of one project")
		}
		if projectID == "" {
			return res, badf("no project for the branches: you have no primary project")
		}
	}
	proj, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return res, err
	}
	repo := ""
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID {
			repo = r.RepoPath
		}
	}
	if repo == "" {
		return res, badf("project %s has no replica on this node", proj.Name)
	}
	for _, b := range spec.Branches {
		b = strings.TrimPrefix(strings.TrimSpace(b), "refs/heads/")
		if seen["branch:"+b] {
			continue
		}
		seen["branch:"+b] = true
		if _, err := gitx.Run(ctx, repo, "check-ref-format", "--branch", b); err != nil || strings.HasPrefix(b, "-") {
			return res, badf("%q is not a branch name", b)
		}
		items = append(items, item{branch: b, label: b})
	}
	branch := proj.DefaultBranch
	if branch == "" {
		branch = gitx.DefaultBranch(ctx, repo)
	}
	res.Branch = branch
	base, err := gitx.Run(ctx, repo, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return res, err
	}
	res.Base = base

	var landing []item
	for _, it := range items {
		if it.path != "" {
			if files, err := gitx.UncommittedChanges(ctx, it.path); err == nil && len(files) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s has %d uncommitted file(s): only its commits land", it.a.Name, len(files)))
			}
		}
		tip, err := gitx.Run(ctx, repo, "rev-parse", "--verify", "refs/heads/"+it.branch+"^{commit}")
		if err != nil && it.a == nil {
			return res, badf("no child agent or branch named %q in project %s", it.branch, proj.Name)
		} else if err != nil {
			return res, badf("%s: branch %s not found in project %s", it.label, it.branch, proj.Name)
		}
		if _, err := gitx.Run(ctx, repo, "merge-base", "--is-ancestor", tip, base); err == nil {
			res.Skipped = append(res.Skipped, it.label+": already in "+branch)
			continue
		}
		it.tip = tip
		landing = append(landing, it)
		res.Landing = append(res.Landing, it.label)
	}
	if len(landing) == 0 {
		res.Status = "nothing_to_land"
		res.Note = "Nothing to land: every branch is already in " + branch + "."
		return res, nil
	}

	tmp, err := os.MkdirTemp("", "meowstro-land-")
	if err != nil {
		return res, err
	}
	wtPath := filepath.Join(tmp, "wt")
	cleanup := func() {
		gitx.RemoveWorktree(context.Background(), repo, wtPath)
		os.RemoveAll(tmp)
	}
	if _, err := gitx.Run(ctx, repo, "worktree", "add", "--detach", wtPath, base); err != nil {
		os.RemoveAll(tmp)
		return res, err
	}
	trailer := gitx.AttributionTrailer("Meowstro", m.AttributionEmail(ctx))
	var merged []landItem
	for _, it := range landing {
		msg := "Merge " + it.branch
		if it.a != nil {
			msg += " (" + it.a.Name + ")"
		}
		msg += "\n\n" + trailer
		merged = append(merged, landItem{a: it.a, tip: it.tip, msg: msg, label: it.label})
		if _, err := gitx.Run(ctx, wtPath, "merge", "--no-ff", "-m", msg, it.tip); err != nil {
			files, _ := gitx.Run(ctx, wtPath, "diff", "--name-only", "--diff-filter=U")
			gitx.Run(ctx, wtPath, "merge", "--abort")
			cleanup()
			res.Status = "conflict"
			res.Conflict = it.label
			if files != "" {
				res.ConflictFiles = strings.Split(files, "\n")
			}
			res.Note = fmt.Sprintf("Merge conflict landing %s onto %s: nothing landed, %s untouched. Merge or rebase %s into that branch, then land again.", res.Conflict, branch, branch, branch)
			return res, nil
		}
	}
	merge, err := gitx.Run(ctx, wtPath, "rev-parse", "HEAD")
	if err != nil {
		cleanup()
		return res, err
	}
	res.MergeSHA = merge
	chosen := false
	if check == "" { // no explicit check: choose by what the merged diff touches (landcheck.go)
		names, err := gitx.Run(ctx, wtPath, "diff", "--name-only", base, merge)
		if err != nil {
			cleanup()
			return res, err
		}
		check, res.CheckReason = chooseCheck(strings.Split(names, "\n"))
		res.Check = check
		chosen = true
	}
	run := &landRun{requester: requester.ID, repo: repo, tmp: tmp, wt: wtPath, branch: branch, base: base, merge: merge, check: check, reason: res.CheckReason, chosen: chosen}
	run.setItems(merged)
	if !spec.Fresh {
		if id, head, tree := m.reusableGate(ctx, repo, wtPath, merge, check); id != "" {
			text, landed := m.fastForwardLand(ctx, run, fmt.Sprintf("check reused: task %s passed %s on an identical tree %s (commit %s)", id, check, short(tree), short(head)))
			gitx.RemoveWorktree(ctx, repo, wtPath)
			os.RemoveAll(tmp)
			res.Note = text
			res.Status = "landed"
			if !landed {
				res.Status = "moved"
			}
			return res, nil
		}
	}
	no := false
	t, err := m.StartTask(ctx, requester.ID, TaskSpec{Name: "land " + truncate(landing[0].label, 18), Command: check, Heavy: true,
		WakeOn: WakeOn{Exit: &no}, land: run})
	if err != nil {
		if t.ID == "" { // never registered: nothing else cleans up
			cleanup()
		}
		return res, err
	}
	res.TaskID = t.ID
	if t.State == "queued" {
		res.Status = "queued"
		res.QueuePosition = t.QueuePos
		res.Note = fmt.Sprintf("Queued, position %d: check %q (%s) waits for a heavy slot as task %s (merge %s for now). When it starts it re-merges onto %s if %s moved meanwhile. You are notified when it exits: %s is fast-forwarded only if it passes. Nothing is pushed to any remote.",
			t.QueuePos, check, res.CheckReason, t.ID, short(merge), branch, branch, branch)
		return res, nil
	}
	res.Status = "checking"
	res.Note = fmt.Sprintf("Check %q (%s) runs as heavy task %s on merge %s. You are notified when it exits: %s is fast-forwarded only if it passes and %s has not moved. Nothing is pushed to any remote.",
		check, res.CheckReason, t.ID, short(merge), branch, branch)
	return res, nil
}

// isLandTask reports whether taskID is the check of a landing that has not finished.
func (m *Manager) isLandTask(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lands[taskID] != nil
}

// prepareLand runs when a landing's check task gets its heavy slot, before the check starts (under hq.launch, so it
// is serialised with other promotions and with cancelling a queued task). When the default branch moved since the
// merge was made (typically the landing queued ahead of it), it re-merges onto the new tip, so the check runs on
// what would land and needs no manual re-run. When that cannot go on (a conflict, nothing left to land, a git
// error) it ends the task, cleans up, tells the requester through finishLand and returns errStartHandled.
func (m *Manager) prepareLand(ctx context.Context, taskID string, r *landRun) error {
	note, err := m.remergeLand(ctx, r)
	if err == nil && note == "" {
		return nil
	}
	if err != nil {
		note = fmt.Sprintf("land_work: could not re-merge %s onto the moved %s: %v. Nothing landed, %s untouched.", strings.Join(r.labels, ", "), r.branch, err, r.branch)
	}
	r.abort = note
	code := -1
	m.DB.FinishTask(ctx, taskID, "failed", &code)
	m.publishFailedStart(ctx, taskID, code) // finishLand: removes the worktree and pokes the note
	return errStartHandled
}

// remergeLand redoes the landing's merges on the default branch's current tip when it moved off r.base, skipping
// branches that reached it meanwhile, and points r at the new merge. It returns a note for the requester when the
// landing cannot go on (conflict, nothing left), "" when the check may run.
func (m *Manager) remergeLand(ctx context.Context, r *landRun) (string, error) {
	cur, err := gitx.Run(ctx, r.repo, "rev-parse", "--verify", "refs/heads/"+r.branch+"^{commit}")
	if err != nil {
		return "", err
	}
	if cur == r.base {
		return "", nil
	}
	if _, err := gitx.Run(ctx, r.wt, "checkout", "--quiet", "--force", "--detach", cur); err != nil {
		return "", err
	}
	what := strings.Join(r.labels, ", ")
	var kept []landItem
	for _, it := range r.items {
		if _, err := gitx.Run(ctx, r.repo, "merge-base", "--is-ancestor", it.tip, cur); err == nil {
			continue // landed meanwhile
		}
		if _, err := gitx.Run(ctx, r.wt, "merge", "--no-ff", "-m", it.msg, it.tip); err != nil {
			files, _ := gitx.Run(ctx, r.wt, "diff", "--name-only", "--diff-filter=U")
			gitx.Run(ctx, r.wt, "merge", "--abort")
			if files != "" {
				files = " in " + strings.ReplaceAll(files, "\n", ", ")
			}
			return fmt.Sprintf("land_work: %s moved from %s to %s while the check of %s was queued, and re-merging %s onto it conflicts%s: nothing landed, %s untouched, no check ran. Merge or rebase %s into that branch, then land again.",
				r.branch, short(r.base), short(cur), what, it.label, files, r.branch, r.branch), nil
		}
		kept = append(kept, it)
	}
	if len(kept) == 0 {
		return fmt.Sprintf("land_work: everything in %s reached %s while its check was queued: nothing to land, no check ran.", what, r.branch), nil
	}
	merge, err := gitx.Run(ctx, r.wt, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if r.movedFrom == "" {
		r.movedFrom = r.base
	}
	if r.chosen { // the check follows what would land now: choose it again from the new merge's diff
		names, err := gitx.Run(ctx, r.wt, "diff", "--name-only", cur, merge)
		if err != nil {
			return "", err
		}
		r.check, r.reason = chooseCheck(strings.Split(names, "\n"))
	}
	r.base, r.merge = cur, merge
	r.setItems(kept)
	return "", nil
}

// registerLand ties a land run to its task before the task can finish.
func (m *Manager) registerLand(taskID string, r *landRun) {
	m.mu.Lock()
	if m.lands == nil {
		m.lands = map[string]*landRun{}
	}
	m.lands[taskID] = r
	m.mu.Unlock()
}

// finishLand acts once on a land task's end (exit, kill, cancel or failed start): fast-forward on a green check
// when the default branch has not moved, otherwise leave it; always remove the temporary worktree and tell the
// requester. state is the task's final state (exited, failed, killed). It is a no-op for other tasks.
func (m *Manager) finishLand(taskID, state string, code int) {
	m.mu.Lock()
	r := m.lands[taskID]
	delete(m.lands, taskID)
	m.mu.Unlock()
	if r == nil {
		return
	}
	ctx := context.Background()
	what := strings.Join(r.labels, ", ")
	tail := func() string {
		out, _, _ := m.DB.TaskOutput(ctx, taskID, 0)
		return lastLines(StripANSI(string(out)), 40)
	}
	var text string
	switch {
	case r.abort != "":
		text = r.abort
	case state == "killed":
		text = fmt.Sprintf("land_work: the check of %s was stopped (task %s): nothing landed, %s untouched at %s.", what, taskID, r.branch, short(r.base))
	case state != "exited" || code != 0:
		text = fmt.Sprintf("land_work: check %q FAILED (exit %d) on merge %s of %s: nothing landed, %s untouched at %s. Check chosen: %s.\nLast output:\n%s\n(task_output task_id=%s for more.)",
			r.check, code, short(r.merge), what, r.branch, short(r.base), r.reason, tail(), taskID)
	default:
		text, _ = m.fastForwardLand(ctx, r, fmt.Sprintf("Check %q passed (exit 0; chosen: %s)", r.check, r.reason))
	}
	gitx.RemoveWorktree(ctx, r.repo, r.wt)
	os.RemoveAll(r.tmp)
	m.Poke(r.requester, text)
}

// fastForwardLand moves the default branch from r.base to r.merge (compare-and-swap, never pushed) and tells the
// landed cats. checked says why it may (the check that passed, or the reused one). It returns the text for the
// requester and whether the branch moved.
func (m *Manager) fastForwardLand(ctx context.Context, r *landRun, checked string) (string, bool) {
	what := strings.Join(r.labels, ", ")
	remerged := ""
	if r.movedFrom != "" {
		remerged = fmt.Sprintf(" (re-merged onto %s at start: it moved from %s while the check was queued)", r.branch, short(r.movedFrom))
	}
	cur, _ := gitx.Run(ctx, r.repo, "rev-parse", "--verify", "refs/heads/"+r.branch)
	moved := cur != r.base
	if !moved {
		// compare-and-swap: refused if the branch moved since the check above
		_, err := gitx.Run(ctx, r.repo, "update-ref", "-m", "land_work: "+what, "refs/heads/"+r.branch, r.merge, r.base)
		if err != nil {
			cur, _ = gitx.Run(ctx, r.repo, "rev-parse", "--verify", "refs/heads/"+r.branch)
			moved = true
		}
	}
	if moved {
		return fmt.Sprintf("land_work: %s on merge %s of %s, but %s moved during the check (was %s, now %s): nothing landed. Re-run land_work.",
			checked, short(r.merge), what, r.branch, short(r.base), short(cur)), false
	}
	for _, a := range r.agents {
		m.InvalidateGit(a.ID)
		m.SystemNote(ctx, a, fmt.Sprintf("Landed into %s at %s (%s).", r.branch, short(r.merge), checked))
		m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{Merged: events.Ptr(true)})
	}
	return fmt.Sprintf("land_work: landed %s. %s fast-forwarded %s..%s (merge %s)%s. %s. Not pushed to any remote.",
		what, r.branch, short(r.base), short(r.merge), r.merge, remerged, checked), true
}

// reusableGate looks for a check the node itself already ran green on a tree identical to the merge's: a finished
// task row (exit 0, clean worktree at start and end, head unchanged) whose command is check or the full gate (which
// covers backend, frontend and docs), and whose head commit has the merge commit's tree. Only the task table is
// trusted, never a file. It returns the task id, its head and the tree, or "" when nothing qualifies.
func (m *Manager) reusableGate(ctx context.Context, repo, wt, merge, check string) (id, head, tree string) {
	cmds := []string{check}
	if check != DefaultLandCheck {
		cmds = append(cmds, DefaultLandCheck)
	}
	tasks, err := m.DB.CleanPassedTasks(ctx, cmds, 50)
	if err != nil || len(tasks) == 0 {
		return "", "", ""
	}
	want, err := gitx.Run(ctx, wt, "rev-parse", merge+"^{tree}")
	if err != nil {
		return "", "", ""
	}
	for _, t := range tasks {
		// Only a run in the task agent's own worktree root counts. A task started with a subdirectory cwd could run
		// a committed stand-in (x/scripts/gate.sh: exit 0) under the same command string. A land check runs in the
		// temp land worktree but its head/dirty are recorded from the requester's worktree (StartTask), so its row
		// says "passed on the Purrvisor's HEAD", a tree it never ran on; its cwd is not the agent root either.
		a, err := m.DB.GetAgent(ctx, t.AgentID)
		if err != nil {
			continue
		}
		root := m.checkRoot(a)
		if root == "" || t.Cwd == "" || filepath.Clean(t.Cwd) != filepath.Clean(root) {
			continue
		}
		if got, err := gitx.Run(ctx, repo, "rev-parse", "--verify", t.HeadEnd+"^{tree}"); err == nil && got == want {
			return t.ID, t.HeadEnd, want
		}
	}
	return "", "", ""
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// DefaultCodeChecks fills in the checks of a code assignment that declares none (and no requirements), so a code
// kitten always has a check to verify on: scripts/gate.sh when the project's default branch has it, narrowed to
// "scripts/gate.sh backend" or "scripts/gate.sh frontend" when the scope names exactly one of those sides and the
// script knows that side. It reports the command it chose, or "" when it left the spec alone (other kinds, declared
// checks or requirements, or no scripts/gate.sh in the project).
func (m *Manager) DefaultCodeChecks(ctx context.Context, projectID string, spec *AssignmentSpec) string {
	if spec == nil || (spec.Kind != "" && spec.Kind != "code") || len(spec.Checks) > 0 || len(spec.Requirements) > 0 {
		return ""
	}
	proj, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return ""
	}
	repo := ""
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID {
			repo = r.RepoPath
		}
	}
	if repo == "" {
		return ""
	}
	branch := proj.DefaultBranch
	if branch == "" {
		branch = gitx.DefaultBranch(ctx, repo)
	}
	script, err := gitx.Run(ctx, repo, "cat-file", "-p", branch+":"+DefaultLandCheck)
	if err != nil {
		return ""
	}
	cmd := DefaultLandCheck
	if side := scopeSide(spec.Scope); side != "" && strings.Contains(script, side) {
		cmd += " " + side
	}
	spec.Checks = []store.AssignmentCheck{{Label: "gate", Command: cmd}}
	return cmd
}

// scopeSide is "backend" or "frontend" when the scope mentions exactly one of them, else "".
func scopeSide(scope string) string {
	s := strings.ToLower(scope)
	be, fe := strings.Contains(s, "backend"), strings.Contains(s, "frontend")
	switch {
	case be && !fe:
		return "backend"
	case fe && !be:
		return "frontend"
	}
	return ""
}
