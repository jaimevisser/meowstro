package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Memory repo sync (docs/sync.md stage 1): every node pulls the memory repo of every paired peer as a git bundle
// into refs/peers/<node>, merges it and reindexes the files that changed. History is never rewritten or forced.

// MaxBundleBytes is the largest memory bundle a node serves or accepts.
const MaxBundleBytes = 32 << 20

// ErrBundleTooLarge: the bundle would exceed MaxBundleBytes (HTTP 413).
var ErrBundleTooLarge = errors.New("memory bundle too large")

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	nodeIDRE = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)
)

type syncState struct {
	mu        sync.Mutex
	running   map[string]bool // peer id -> a pull is running
	again     map[string]bool // a nudge arrived during the running pull
	last      map[string]time.Time
	started   map[string]int64         // peer id -> number of the newest round that started
	finished  map[string]int64         // peer id -> number of the newest round that finished (rounds of a peer run one at a time)
	rounds    sync.WaitGroup           // one per running pull; Close waits for them (a pull writes the data dir)
	closed    bool                     // guarded by mu: no pull starts after Close begins
	nudgedSeq int64                    // newest local op already announced to the peers
	repoErr   map[string]string        // project id -> why its repo replica could not be created/refreshed
	diverged  map[string][]string      // project id -> branches that differ from the peer's and were left alone
	secrets   map[string]SecretsStatus // peer id -> last secrets pull
}

// nodeTag is the lowercase last 6 characters of this node's id: the suffix of every log file it writes.
func (m *Manager) nodeTag() string {
	id := strings.ToLower(m.NodeID)
	if len(id) > 6 {
		id = id[len(id)-6:]
	}
	return id
}

// ---------- serving ----------

// MemoryHead is the commit sha of the memory repo's HEAD ("" when there is none).
func (m *Manager) MemoryHead() string {
	out, err := m.memGit("rev-parse", "-q", "--verify", "HEAD^{commit}")
	if err != nil || !shaRE.MatchString(out) {
		return ""
	}
	return out
}

// MemoryBundle returns a git bundle of HEAD without what the caller already has (have = shas it holds; unknown ones
// are ignored). nil, nil = the caller has everything.
func (m *Manager) MemoryBundle(ctx context.Context, have []string) ([]byte, error) {
	head := m.MemoryHead()
	if head == "" {
		return nil, nil
	}
	args := []string{"bundle", "create", "-", "HEAD"}
	for _, h := range have {
		if !shaRE.MatchString(h) {
			continue
		}
		if _, err := m.memGit("cat-file", "-e", h+"^{commit}"); err != nil {
			continue
		}
		if _, err := m.memGit("merge-base", "--is-ancestor", head, h); err == nil {
			return nil, nil
		}
		args = append(args, "^"+h)
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", m.memoryDir()}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, rerr := io.ReadAll(io.LimitReader(pipe, MaxBundleBytes+1))
	if len(b) > MaxBundleBytes {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, ErrBundleTooLarge
	}
	if err := cmd.Wait(); err != nil || rerr != nil {
		return nil, fmt.Errorf("git bundle: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	return b, nil
}

// ---------- pulling ----------

// SyncPeerStatus is one peer in GET /sync/status.
type SyncPeerStatus struct {
	NodeID      string `json:"node_id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Fingerprint string `json:"fingerprint,omitempty"`
	KeyChanged  bool   `json:"key_changed,omitempty"`
	Registered  bool   `json:"registered"` // both sides pinned each other: signed calls work
	Memory      struct {
		Tip       string `json:"tip"`
		OKAt      int64  `json:"ok_at"`
		AttemptAt int64  `json:"attempt_at"`
		Error     string `json:"error"`
		Syncing   bool   `json:"syncing"`
	} `json:"memory"`
	Ops struct {
		OKAt        int64  `json:"ok_at"`
		Behind      int64  `json:"behind"`
		NeedsResync bool   `json:"needs_resync"`
		Error       string `json:"error"`
	} `json:"ops"`
	Secrets SecretsStatus `json:"secrets"`
}

// SyncRepoStatus is a project whose repo sync failed or diverged.
type SyncRepoStatus struct {
	ProjectID string   `json:"project_id"`
	Name      string   `json:"name"`
	Error     string   `json:"error,omitempty"`
	Diverged  []string `json:"diverged,omitempty"`
}

// SyncStatusView is GET /sync/status. Its keys are in sorted order (it replaced a map).
type SyncStatusView struct {
	BlobsPending   int              `json:"blobs_pending"`
	NodeID         string           `json:"node_id"`
	Parked         []store.ParkedOp `json:"parked"`
	Peers          []SyncPeerStatus `json:"peers"`
	Repos          []SyncRepoStatus `json:"repos"`
	SecretsMissing int              `json:"secrets_missing"`
}

// SyncStatus is GET /sync/status.
func (m *Manager) SyncStatus(ctx context.Context) (SyncStatusView, error) {
	ns, err := m.DB.ListNodes(ctx)
	if err != nil {
		return SyncStatusView{}, err
	}
	peers := []SyncPeerStatus{}
	for _, n := range ns {
		if n.IsSelf || n.URL == "" { // node rows without a URL are stubs made for rows that point at a node we are not paired with
			continue
		}
		sp, err := m.DB.GetSyncPeer(ctx, n.ID)
		if err != nil {
			return SyncStatusView{}, err
		}
		var ps SyncPeerStatus
		ps.NodeID, ps.Name, ps.Status = n.ID, n.Name, n.Status
		ps.Fingerprint, ps.KeyChanged = m.NodeFingerprint(ctx, n.ID), m.KeyChanged(n.ID)
		if k, err := m.DB.GetNodeKey(ctx, n.ID); err == nil {
			ps.Registered = k.RegSent
		}
		ps.Memory.Tip, ps.Memory.OKAt, ps.Memory.AttemptAt, ps.Memory.Error = sp.MemoryTip, sp.MemoryOKAt, sp.AttemptAt, sp.LastError
		m.sy.mu.Lock()
		ps.Memory.Syncing = m.sy.running[n.ID]
		m.sy.mu.Unlock()
		ps.Ops.OKAt, ps.Ops.Behind, ps.Ops.NeedsResync, ps.Ops.Error = sp.OpsOKAt, sp.OpsBehind, sp.NeedsResync, sp.OpsError
		m.sy.mu.Lock()
		ps.Secrets = m.sy.secrets[n.ID]
		m.sy.mu.Unlock()
		peers = append(peers, ps)
	}
	parked, err := m.DB.ListParked(ctx)
	if err != nil {
		return SyncStatusView{}, err
	}
	repos := []SyncRepoStatus{}
	m.sy.mu.Lock()
	ids := map[string]bool{}
	for id := range m.sy.repoErr {
		ids[id] = true
	}
	for id := range m.sy.diverged {
		ids[id] = true
	}
	for id := range ids {
		rs := SyncRepoStatus{ProjectID: id, Error: m.sy.repoErr[id], Diverged: m.sy.diverged[id]}
		if p, err := m.DB.GetProject(ctx, id); err == nil {
			rs.Name = p.Name
		}
		repos = append(repos, rs)
	}
	m.sy.mu.Unlock()
	var pending int
	m.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachment WHERE blob_state='remote'`).Scan(&pending)
	// secrets this node should hold but does not (yet): a holder has to be online to seal them to this node
	var missing int
	m.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM git_credential c WHERE NOT EXISTS (SELECT 1 FROM git_credential_secret s WHERE s.credential_id=c.id AND s.node_id=?))
		+ (SELECT COUNT(*) FROM provider_account a WHERE a.credential_kind='token' AND NOT EXISTS (SELECT 1 FROM account_secret s WHERE s.account_id=a.id AND s.node_id=?))`, m.NodeID, m.NodeID).Scan(&missing)
	return SyncStatusView{NodeID: m.NodeID, Peers: peers, Parked: parked, Repos: repos, BlobsPending: pending, SecretsMissing: missing}, nil
}

// SyncAllMemory pulls from every paired peer and waits (POST /sync/run).
func (m *Manager) SyncAllMemory(ctx context.Context) {
	ns, _ := m.DB.ListNodes(ctx)
	var wg sync.WaitGroup
	for _, n := range ns {
		if n.IsSelf || n.URL == "" {
			continue
		}
		wg.Add(1)
		go func(n store.Node) { defer wg.Done(); m.syncPeer(ctx, n, true) }(n)
	}
	wg.Wait()
}

// NudgeFrom handles POST /mesh/nudge: pull from that peer in the background.
func (m *Manager) NudgeFrom(nodeID string) {
	n, err := m.DB.GetNode(m.ctx, nodeID)
	if err != nil || n.IsSelf || n.URL == "" {
		return
	}
	go m.SyncMemoryPeer(m.ctx, n)
}

// SyncMemoryPeer pulls and merges the peer's memory repo once (a nudge that arrives meanwhile triggers one more
// round). Only one pull per peer runs at a time; the outcome is stored in sync_peer.
func (m *Manager) SyncMemoryPeer(ctx context.Context, n store.Node) { m.syncPeer(ctx, n, false) }

// syncPeer is SyncMemoryPeer; wait = an explicit run (POST /sync/run) that must not return before a round that
// started after its request has finished: it waits for the running round and the one its request asked for, and runs
// that round itself when the runner stopped without it (a failed round does not repeat for a nudge).
func (m *Manager) syncPeer(ctx context.Context, n store.Node, wait bool) {
	m.sy.mu.Lock()
	if m.sy.running == nil {
		m.sy.running, m.sy.again, m.sy.last = map[string]bool{}, map[string]bool{}, map[string]time.Time{}
		m.sy.started, m.sy.finished = map[string]int64{}, map[string]int64{}
	}
	want := m.sy.started[n.ID] + 1 // the first round that starts after this request
	if m.sy.running[n.ID] {
		m.sy.again[n.ID] = true // the runner starts round `want` when its round ends (unless that round failed)
	}
	for m.sy.running[n.ID] {
		m.sy.mu.Unlock()
		if !wait || ctx.Err() != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
		m.sy.mu.Lock()
		if m.sy.finished[n.ID] >= want {
			m.sy.mu.Unlock()
			return
		}
	}
	if m.sy.closed {
		m.sy.mu.Unlock()
		return
	}
	m.sy.running[n.ID] = true
	m.sy.rounds.Add(1)
	m.sy.mu.Unlock()
	defer m.sy.rounds.Done()
	// the round stops when the caller gives up or the node closes; each call to the peer has its own deadline
	// (peerCallTimeout), the round as a whole has none: a long catch-up that keeps making progress finishes here
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	for {
		m.sy.mu.Lock()
		m.sy.last[n.ID] = time.Now()
		m.sy.again[n.ID] = false
		m.sy.started[n.ID]++
		round := m.sy.started[n.ID]
		m.sy.mu.Unlock()
		m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{NodeID: n.ID})
		changed, tip, err := m.pullMemory(ctx, n)
		m.saveMemoryResult(n, changed, tip, err) // visible before the (longer) ops, repo and blob work below
		behind, resync, oerr := m.pullOps(ctx, n)
		if oerr == nil {
			m.pullSecrets(ctx, n)
			m.syncRepos(ctx, n)
			m.fetchBlobs(ctx)
		}
		if ctx.Err() != nil {
			m.sy.mu.Lock()
			m.sy.running[n.ID] = false
			m.sy.mu.Unlock()
			return
		}
		sp, _ := m.DB.GetSyncPeer(m.ctx, n.ID)
		sp.AttemptAt = store.Now()
		if oerr != nil {
			sp.OpsError = oerr.Error()
			slog.Warn("ops sync", "peer", n.Name, "err", oerr)
		} else {
			sp.OpsError, sp.OpsOKAt = "", sp.AttemptAt
		}
		sp.OpsBehind, sp.NeedsResync = behind, resync
		m.DB.SaveSyncPeer(m.ctx, sp)
		m.sy.mu.Lock()
		m.sy.finished[n.ID] = round
		again := m.sy.again[n.ID] && err == nil && oerr == nil
		if !again {
			m.sy.running[n.ID] = false
		}
		m.sy.mu.Unlock()
		m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{NodeID: n.ID})
		if !again {
			break
		}
	}
}

// closeSync stops new pulls and waits for the running ones (their context is already cancelled), at most limit.
func (m *Manager) closeSync(limit time.Duration) {
	m.sy.mu.Lock()
	m.sy.closed = true
	m.sy.mu.Unlock()
	done := make(chan struct{})
	go func() { m.sy.rounds.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		slog.Warn("close: peer sync still unwinding")
	}
}

// maybePull is called after a successful health poll: pull when the peer just came online or the last pull is
// older than a minute.
func (m *Manager) maybePull(n store.Node, cameOnline bool) {
	m.sy.mu.Lock()
	last := m.sy.last[n.ID]
	busy := m.sy.running[n.ID]
	m.sy.mu.Unlock()
	if !busy && (cameOnline || time.Since(last) >= 55*time.Second) {
		go m.SyncMemoryPeer(m.ctx, n)
	}
}

// peerCallTimeout bounds one call to a peer, reading its answer included (callers may set a shorter deadline): a
// peer that stops answering fails the call. It is per call, not per sync round, so the local work between calls
// (applying a page of ops, which is slow on a loaded machine) never counts against it.
const peerCallTimeout = 60 * time.Second

// peerReq makes one signed call to a peer. The caller closes the body, which also ends the call's deadline.
func (m *Manager) peerReq(ctx context.Context, n store.Node, method, path string, body []byte) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, peerCallTimeout)
	req, err := http.NewRequestWithContext(ctx, method, n.URL+"/api/v1"+path, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, err
	}
	if err := m.signCall(ctx, req, n, body); err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

// cancelOnClose ends a call's context when its body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// nudgePeers tells every paired peer that this node has new memory commits.
func (m *Manager) nudgePeers() {
	if m.ctx.Err() != nil {
		return
	}
	ns, err := m.DB.ListNodes(m.ctx)
	if err != nil {
		return
	}
	body, _ := json.Marshal(map[string]string{"node_id": m.NodeID})
	for _, n := range ns {
		if n.IsSelf || n.URL == "" {
			continue
		}
		go func(n store.Node) {
			ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
			defer cancel()
			if resp, err := m.peerReq(ctx, n, "POST", "/mesh/nudge", body); err == nil {
				resp.Body.Close()
			}
		}(n)
	}
}

// pullMemory fetches the peer's new commits and merges them. changed = files in our repo changed; tip = the peer
// HEAD that is now merged.
func (m *Manager) pullMemory(ctx context.Context, n store.Node) (changed bool, tip string, err error) {
	if !nodeIDRE.MatchString(n.ID) {
		return false, "", errors.New("bad node id")
	}
	resp, err := m.peerReq(ctx, n, "GET", "/mesh/cursors", nil)
	if err != nil {
		return false, "", err
	}
	var cur struct {
		MemoryHead string `json:"memory_head"`
	}
	ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&cur) == nil
	resp.Body.Close()
	if !ok {
		return false, "", fmt.Errorf("peer answered %s to /mesh/cursors", resp.Status)
	}
	if cur.MemoryHead == "" {
		return false, "", nil
	}
	if !shaRE.MatchString(cur.MemoryHead) {
		return false, "", errors.New("peer sent a bad memory head")
	}
	ref := "refs/peers/" + n.ID
	sp, _ := m.DB.GetSyncPeer(ctx, n.ID)
	if have, err := m.memGit("rev-parse", "-q", "--verify", ref); err == nil && have == cur.MemoryHead && sp.MemoryTip == have {
		return false, have, nil // nothing new
	}
	haves := []string{}
	if sp.MemoryTip != "" {
		haves = append(haves, sp.MemoryTip)
	}
	if h := m.MemoryHead(); h != "" {
		haves = append(haves, h)
	}
	resp, err = m.peerReq(ctx, n, "GET", "/mesh/memory/bundle?have="+url.QueryEscape(strings.Join(haves, ",")), nil)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 204:
		// we already hold everything the peer has; make the ref point at its head so the merge is a no-op
		if _, err := m.memGit("cat-file", "-e", cur.MemoryHead+"^{commit}"); err != nil {
			return false, "", errors.New("peer says we are up to date but its head is unknown here")
		}
		m.memGit("update-ref", ref, cur.MemoryHead)
	case 200:
		f, err := os.CreateTemp("", "meowstro-memory-*.bundle")
		if err != nil {
			return false, "", err
		}
		defer os.Remove(f.Name())
		nb, err := io.Copy(f, io.LimitReader(resp.Body, MaxBundleBytes+1))
		f.Close()
		if err != nil {
			return false, "", err
		}
		if nb > MaxBundleBytes {
			return false, "", ErrBundleTooLarge
		}
		if out, err := m.memGit("fetch", "-q", f.Name(), "+HEAD:"+ref); err != nil {
			return false, "", fmt.Errorf("git fetch: %s", out)
		}
	case 413:
		return false, "", errors.New("the peer's memory bundle is over 32 MiB")
	default:
		return false, "", fmt.Errorf("peer answered %s to the bundle request", resp.Status)
	}
	tip, err = m.memGit("rev-parse", "-q", "--verify", ref)
	if err != nil {
		return false, "", errors.New("fetched ref missing")
	}
	changed, err = m.mergeMemory(ctx, n, ref)
	if err != nil {
		return false, "", err
	}
	return changed, tip, nil
}

// ---------- merging ----------

// mergeMemory merges ref into HEAD under both repo locks and reindexes what changed.
func (m *Manager) mergeMemory(ctx context.Context, n store.Node, ref string) (bool, error) {
	m.kn.mu.Lock()
	defer m.kn.mu.Unlock()
	m.kn.gitMu.Lock()
	defer m.kn.gitMu.Unlock()
	m.commitLocked("sync: local changes")
	old := m.MemoryHead()
	if _, err := m.memGit("merge", "--no-edit", "--allow-unrelated-histories", "-m", "sync: "+n.Name, ref); err != nil {
		if rerr := m.resolveConflicts(ref); rerr != nil {
			m.memGit("merge", "--abort")
			return false, fmt.Errorf("merge: %w", rerr)
		}
	}
	cur := m.MemoryHead()
	if cur == old {
		return false, nil
	}
	var names []string
	if old == "" {
		out, _ := m.memGit("ls-files", "-z")
		names = strings.Split(out, "\x00")
	} else {
		out, _ := m.memGit("diff", "--name-only", "-z", old, cur)
		names = strings.Split(out, "\x00")
	}
	m.reindexFiles(ctx, names)
	return true, nil
}

type side struct {
	body   []byte
	exists bool
	ts     int64
	sha    string // commit that last touched the path on that side
}

func (m *Manager) conflictSide(stage, ref, path string) side {
	var s side
	if out, err := exec.Command("git", "-C", m.memoryDir(), "show", ":"+stage+":"+path).Output(); err == nil {
		s.body, s.exists = out, true
	}
	if out, err := m.memGit("log", "-1", "--format=%ct %H", ref, "--", path); err == nil {
		if f := strings.Fields(out); len(f) == 2 {
			s.ts, _ = strconv.ParseInt(f[0], 10, 64)
			s.sha = f[1]
		}
	}
	return s
}

// resolveConflicts settles every conflicted path deterministically (the same winner on both nodes): the side whose
// last change to the path is newer wins (tie: higher commit sha), the loser's content is kept under .conflicts/ so
// nothing is lost. Log files are single-writer, so this only ever applies to manuals (or legacy same-named logs).
// gitMu is held.
func (m *Manager) resolveConflicts(ref string) error {
	out, err := m.memGit("diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil || out == "" {
		return errors.New("merge failed without conflicts: " + out)
	}
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		ours, theirs := m.conflictSide("2", "HEAD", p), m.conflictSide("3", ref, p)
		oursWins := ours.ts > theirs.ts || (ours.ts == theirs.ts && ours.sha >= theirs.sha)
		win, lose, winStage := ours, theirs, "--ours"
		if !oursWins {
			win, lose, winStage = theirs, ours, "--theirs"
		}
		if win.exists {
			if _, err := m.memGit("checkout", winStage, "--", p); err != nil {
				return fmt.Errorf("resolve %s: %w", p, err)
			}
			if _, err := m.memGit("add", "--", p); err != nil {
				return err
			}
		} else if _, err := m.memGit("rm", "-q", "--", p); err != nil {
			return fmt.Errorf("resolve %s: %w", p, err)
		}
		if lose.exists {
			sha := lose.sha
			if len(sha) > 7 {
				sha = sha[:7]
			}
			dst := filepath.Join(".conflicts", strings.ReplaceAll(p, "/", "__"))
			if strings.HasPrefix(p, "manuals/") && !strings.Contains(strings.TrimPrefix(p, "manuals/"), "/") {
				dst = filepath.Join("manuals", ".conflicts", strings.TrimPrefix(p, "manuals/"))
			}
			dst = strings.TrimSuffix(dst, ".md") + "." + sha + ".md"
			full := filepath.Join(m.memoryDir(), dst)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, lose.body, 0o644); err != nil {
				return err
			}
			slog.Warn("memory sync conflict", "path", p, "kept", dst)
		}
	}
	if _, err := m.memGit("add", "-A"); err != nil {
		return err
	}
	if out, err := m.memGit("commit", "--no-edit", "-q"); err != nil {
		return fmt.Errorf("commit merge: %s", out)
	}
	return nil
}

// reindexFiles refreshes the search index for the files a merge changed (kn.mu held).
func (m *Manager) reindexFiles(ctx context.Context, names []string) {
	sort.Strings(names)
	for _, rel := range names {
		if rel == "" {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join(m.memoryDir(), filepath.FromSlash(rel)))
		parts := strings.Split(rel, "/")
		switch {
		case parts[0] == "manuals" && len(parts) == 2 && strings.HasSuffix(rel, ".md"):
			name := strings.TrimSuffix(parts[1], ".md")
			if !manualNameRE.MatchString(name) {
				continue
			}
			if rerr != nil {
				m.DB.KnowledgeDropManual(ctx, name)
			} else {
				m.DB.KnowledgeIndexManual(ctx, store.KnowledgeManual{Name: name, Description: manualDescription(string(b)), Body: string(b)})
			}
		case parts[0] == "general" || parts[0] == "projects":
			var es []store.KnowledgeEntry
			if rerr == nil {
				es = parseLogFile(rel, string(b))
			}
			if err := m.DB.KnowledgeReplaceFile(ctx, rel, es); err != nil {
				slog.Warn("memory reindex", "file", rel, "err", err)
			}
		}
	}
}

// saveMemoryResult stores the outcome of a memory pull in sync_peer.
func (m *Manager) saveMemoryResult(n store.Node, changed bool, tip string, err error) {
	sp, _ := m.DB.GetSyncPeer(m.ctx, n.ID)
	sp.AttemptAt = store.Now()
	if err != nil {
		sp.LastError = err.Error()
		slog.Warn("memory sync", "peer", n.Name, "err", err)
	} else {
		sp.LastError, sp.MemoryOKAt = "", sp.AttemptAt
		if tip != "" {
			sp.MemoryTip = tip
		}
	}
	m.DB.SaveSyncPeer(m.ctx, sp)
	if changed {
		m.Bus.Publish("knowledge.updated", "", "", events.KnowledgeUpdated{Kind: "sync", Project: ""})
	}
}
