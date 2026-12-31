package core

import (
	"context"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Git-derived fields of a cat (its change summary and the revision of its cwd) come from one cached snapshot per
// cat, so listing many cats never runs git under a lock or without a bound:
//
//   - one refresh per cat at a time (single flight); concurrent readers wait on the same refresh;
//   - each refresh has its own deadline (GitInfoTimeout, real time: it kills git) and at most gitRefreshSlots run
//     at once, so a hung git in one worktree costs one slot, never the caller;
//   - a finished snapshot is reused for GitInfoTTL (wall clock, like the change cache it replaces); InvalidateGit
//     drops it at once (Meowstro's own commit, merge, land, worktree switch, AgentViewFresh);
//   - readers bound their wait with their context: list views use GitWait (ListGitWait on the node clock) and then
//     read the last good snapshot, marked Stale, instead of waiting for git.
//
// The snapshot lock (gmu) is never held while git runs, and Manager.mu is not involved at all.
const (
	GitInfoTTL      = 3 * time.Second
	GitInfoTimeout  = 15 * time.Second
	ListGitWait     = 3 * time.Second
	gitRefreshSlots = 8
)

// GitInfo is a cat's git-derived state.
type GitInfo struct {
	Changes store.Changes
	// Rev is the cat's cwd revision. Zero (OK false) when it cannot be read and whenever Stale: a stale revision
	// must not verify anything.
	Rev Revision
	// Stale: no refresh finished in time (the wait ended or the refresh timed out). Changes are then the last good
	// values (zero when there are none), and Known says whether there were any.
	Stale bool
	Known bool
}

type gitSnap struct {
	changes  store.Changes
	rev      Revision
	at       time.Time
	timedOut bool
}

type gitEntry struct {
	done chan struct{} // closed when the refresh finished; snap is then set
	snap gitSnap
}

type gitState struct {
	gmu    sync.Mutex
	cur    map[string]*gitEntry // agent id -> latest refresh (running or finished)
	last   map[string]gitSnap   // agent id -> last snapshot that did not time out
	slots  chan struct{}
	wg     sync.WaitGroup // running refreshes; Close waits for them
	closed bool
}

func (e *gitEntry) finished() bool {
	select {
	case <-e.done:
		return true
	default:
		return false
	}
}

// entry returns the cat's current refresh, starting one when there is none or the finished one is older than
// GitInfoTTL. nil once the node is closing.
func (m *Manager) gitEntryFor(a store.Agent) *gitEntry {
	g := &m.git
	g.gmu.Lock()
	defer g.gmu.Unlock()
	if g.closed {
		return nil
	}
	if g.cur == nil {
		g.cur, g.last, g.slots = map[string]*gitEntry{}, map[string]gitSnap{}, make(chan struct{}, gitRefreshSlots)
	}
	e := g.cur[a.ID]
	if e != nil && (!e.finished() || time.Since(e.snap.at) < GitInfoTTL) {
		return e
	}
	e = &gitEntry{done: make(chan struct{})}
	g.cur[a.ID] = e
	g.wg.Add(1)
	go m.refreshGit(a, e)
	return e
}

// refreshGit computes one snapshot within GitInfoTimeout (waiting for a slot counts towards it).
func (m *Manager) refreshGit(a store.Agent, e *gitEntry) {
	g := &m.git
	defer g.wg.Done()
	ctx, cancel := context.WithTimeout(m.ctx, GitInfoTimeout)
	defer cancel()
	var s gitSnap
	select {
	case g.slots <- struct{}{}:
		if m.Cfg.GitInfoHook != nil {
			m.Cfg.GitInfoHook(ctx, a.ID)
		}
		s = m.computeGit(ctx, a)
		<-g.slots
	case <-ctx.Done():
	}
	s.at = time.Now()
	s.timedOut = ctx.Err() != nil
	g.gmu.Lock()
	e.snap = s
	if !s.timedOut && g.cur[a.ID] == e { // an invalidated refresh must not overwrite a newer one's result
		g.last[a.ID] = s
	}
	g.gmu.Unlock()
	close(e.done)
}

func (m *Manager) computeGit(ctx context.Context, a store.Agent) gitSnap {
	var s gitSnap
	s.rev = m.observeRevision(ctx, a)
	if a.WorktreePath == "" {
		return s
	}
	if wt, err := m.DB.AgentWorktree(ctx, a.ID); err == nil {
		if files, err := gitx.EffectiveChanges(ctx, wt.Path, m.reviewTip(ctx, wt), wt.BaseRef); err == nil {
			s.changes.Files = len(files)
			for _, f := range files {
				s.changes.Added += f.Added
				s.changes.Removed += f.Removed
			}
		}
	}
	return s
}

// GitInfo is the cat's git-derived state: the cached snapshot when it is younger than GitInfoTTL, otherwise the
// result of a refresh, waited for until ctx ends (and at most GitInfoTimeout, the refresh's own bound). When the
// wait ends first, the last good values are returned marked Stale.
func (m *Manager) GitInfo(ctx context.Context, a store.Agent) GitInfo {
	e := m.gitEntryFor(a)
	if e != nil {
		if !e.finished() { // a finished refresh wins even when ctx has already ended (select picks at random)
			select {
			case <-e.done:
			case <-ctx.Done():
			}
		}
		if e.finished() && !e.snap.timedOut {
			return GitInfo{Changes: e.snap.changes, Rev: e.snap.rev, Known: true}
		}
	}
	m.git.gmu.Lock()
	last, ok := m.git.last[a.ID]
	m.git.gmu.Unlock()
	return GitInfo{Changes: last.changes, Stale: true, Known: ok}
}

// WarmGit starts the refreshes of all cats at once, so a list waits for the slowest one, not for their sum.
func (m *Manager) WarmGit(as []store.Agent) {
	for _, a := range as {
		m.gitEntryFor(a)
	}
}

// GitWait bounds a list view's wait for git info: the returned context ends after ListGitWait on the node clock.
func (m *Manager) GitWait(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	t := m.clk.AfterFunc(ListGitWait, cancel)
	return ctx, func() { t.Stop(); cancel() }
}

// InvalidateGit drops a cat's snapshot so the next read refreshes (the last good values stay for stale reads).
func (m *Manager) InvalidateGit(agentID string) {
	m.git.gmu.Lock()
	delete(m.git.cur, agentID)
	m.git.gmu.Unlock()
}

// closeGit stops new refreshes and waits (up to a few seconds) for running ones; m.ctx is already cancelled, which
// kills their git processes.
func (m *Manager) closeGit() {
	m.git.gmu.Lock()
	m.git.closed = true
	m.git.gmu.Unlock()
	done := make(chan struct{})
	go func() { m.git.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}
