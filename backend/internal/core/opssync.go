package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"net/url"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Shared-table sync (docs/sync.md stage 2): this file is the pulling side. Capture (triggers) and apply (per-column
// last writer wins) live in store/oplog.go.

// maxLiveMessages: per apply batch, how many new transcript messages are pushed to the UI as events.
const maxLiveMessages = 50

const (
	opsBatch    = 500
	opsMaxBytes = 1 << 20
)

// ServeOps is GET /mesh/ops.
func (m *Manager) ServeOps(ctx context.Context, origin string, after int64, limit int, peer string) ([]store.Op, bool, error) {
	if limit <= 0 || limit > opsBatch {
		limit = opsBatch
	}
	if peer != "" && nodeIDRE.MatchString(peer) {
		m.DB.RecordAck(ctx, peer, origin, after)
	}
	return m.DB.OpsAfter(ctx, origin, after, limit, opsMaxBytes)
}

// pullOps fetches and applies the peer's ops (own and relayed) that this node has not applied yet. It returns the
// ops still missing afterwards and whether the peer compacted ops this node still needs.
func (m *Manager) pullOps(ctx context.Context, n store.Node) (behind int64, resync bool, err error) {
	if !nodeIDRE.MatchString(n.ID) {
		return 0, false, fmt.Errorf("bad node id")
	}
	if applied, ch, _ := m.DB.RetryParked(ctx); applied > 0 {
		m.publishChanges(ctx, ch)
	}
	resp, err := m.peerReq(ctx, n.ID, "GET", "/mesh/cursors", nil)
	if err != nil {
		return 0, false, err
	}
	var cur struct {
		Origins map[string]store.OriginRange `json:"origins"`
	}
	ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&cur) == nil
	resp.Body.Close()
	if !ok {
		return 0, false, fmt.Errorf("peer answered %s to /mesh/cursors", resp.Status)
	}
	var snap []string
	for origin, r := range cur.Origins {
		if origin == m.NodeID || !nodeIDRE.MatchString(origin) {
			continue
		}
		have, err := m.DB.SyncCursor(ctx, origin)
		if err != nil {
			return behind, resync, err
		}
		if have < r.Max && r.Min > have+1 {
			snap = append(snap, origin) // the peer compacted ops we still need: copy its state instead
			continue
		}
		b, err := m.pullOrigin(ctx, n, origin, r.Max, have)
		behind += b
		if err != nil {
			return behind, resync, err
		}
	}
	if len(snap) > 0 {
		if err := m.snapshotFrom(ctx, n, cur.Origins, snap); err != nil {
			return behind, true, err
		}
		for _, origin := range snap {
			have, _ := m.DB.SyncCursor(ctx, origin)
			b, err := m.pullOrigin(ctx, n, origin, cur.Origins[origin].Max, have)
			behind += b
			if err != nil {
				return behind, false, err
			}
		}
	}
	if applied, ch, _ := m.DB.RetryParked(ctx); applied > 0 { // a parent row may have arrived from another origin in this round
		m.publishChanges(ctx, ch)
	}
	return behind, resync, nil
}

// pullOrigin applies the ops of one origin after `have` up to max; it returns the ops still missing.
func (m *Manager) pullOrigin(ctx context.Context, n store.Node, origin string, max, have int64) (behind int64, err error) {
	for have < max {
		q := url.Values{"origin": {origin}, "after": {fmt.Sprint(have)}, "limit": {fmt.Sprint(opsBatch)}, "peer": {m.NodeID}}
		resp, err := m.peerReq(ctx, n.ID, "GET", "/mesh/ops?"+q.Encode(), nil)
		if err != nil {
			return max - have, err
		}
		var page struct {
			Ops  []store.Op `json:"ops"`
			More bool       `json:"more"`
		}
		ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&page) == nil
		resp.Body.Close()
		if !ok {
			return max - have, fmt.Errorf("peer answered %s to /mesh/ops", resp.Status)
		}
		if len(page.Ops) == 0 {
			break
		}
		_, _, ch, aerr := m.DB.ApplyOps(ctx, origin, page.Ops, store.Now())
		m.publishChanges(ctx, ch)
		next, _ := m.DB.SyncCursor(ctx, origin)
		if aerr != nil {
			return max - next, aerr
		}
		if next <= have {
			return max - have, fmt.Errorf("ops of %s did not advance the cursor", origin)
		}
		have = next
		if !page.More {
			break
		}
	}
	if have < max {
		return max - have, nil
	}
	return 0, nil
}

// publishChanges tells the UI about applied remote ops through the events the local write paths already use.
func (m *Manager) publishChanges(ctx context.Context, chs []store.Change) {
	seen := map[string]bool{}
	messages := 0
	backlog := false
	var backlogProjects []string
	for _, c := range chs {
		switch c.Table {
		case "project":
			switch c.Kind {
			case "del":
				m.Bus.Publish("project.deleted", "", c.PK, events.Ref{ID: c.PK})
				backlog = true // its backlog items went with it, and with them any claim of this node
			default:
				p, err := m.DB.GetProject(ctx, c.PK)
				if err != nil {
					continue
				}
				if c.Kind == "ins" {
					m.Bus.Publish("project.created", "", p.ID, p)
				} else {
					m.Bus.Publish("project.updated", "", p.ID, p)
				}
			}
		case "canvas_item", "canvas_edge":
			if k := c.Table + c.PK; !seen[k] {
				seen[k] = true
				m.Bus.Publish("canvas.changed", "", c.ProjectID, events.CanvasChanged{ItemID: c.PK})
			}
		case "git_credential":
			m.Bus.Publish("git_credentials.changed", "", "", events.GitCredentialsChanged{ID: c.PK})
		case "provider_account":
			if c.Kind != "del" {
				m.refreshAccountReadiness(ctx, c.PK) // a new account gets its row here: needs sign-in, token pending or CLI missing
			}
			m.Bus.Publish("account.updated", "", "", events.AccountUpdated{ID: c.PK})
		case "agent":
			if c.Kind == "del" {
				continue
			}
			if a, err := m.DB.GetAgent(ctx, c.PK); err == nil {
				if c.Kind == "ins" {
					m.Bus.Publish("agent.created", a.ID, a.ProjectID, a)
				} else {
					m.Bus.Publish("agent.updated", a.ID, a.ProjectID, a)
				}
			}
		case "message":
			if c.Kind == "ins" && messages < maxLiveMessages { // a long backlog is not streamed to the UI: it reloads the transcript
				messages++
				if msg, err := m.DB.GetMessage(ctx, c.PK); err == nil {
					m.Bus.Publish("message.created", msg.AgentID, "", msg)
				}
			}
		case "feed_item":
			if f, err := m.DB.GetFeedItem(ctx, c.PK); err == nil && c.Kind != "del" {
				if c.Kind == "ins" {
					m.Bus.Publish("feed.created", f.AgentID, "", f)
				} else {
					m.Bus.Publish("feed.updated", f.AgentID, "", f)
				}
			}
		case "boop":
			if c.Kind == "del" {
				m.Bus.Publish("boop.deleted", "", "", events.Ref{ID: c.PK})
			} else if b, err := m.DB.GetBoop(ctx, c.PK); err == nil {
				m.Bus.Publish("boop.updated", b.AgentID, "", b)
			}
		case "cat_message":
			if c.Kind == "ins" && messages < maxLiveMessages {
				messages++
				if cm, err := m.DB.GetCatMessage(ctx, c.PK); err == nil {
					m.Bus.Publish("cat_message.created", cm.To.ID, "", cm)
				}
			}
		case "work_item", "work_queue": // the queue is re-read once per Purrvisor (a page can move several items)
			if c.AgentID != "" && !seen["w"+c.AgentID] {
				seen["w"+c.AgentID] = true
				m.publishWork(ctx, c.AgentID)
			}
		case "assignment", "assignment_review":
			asgID, _, _ := strings.Cut(c.PK, "/")
			if c.AgentID == "" || seen["a"+asgID] {
				continue
			}
			seen["a"+asgID] = true
			if asg, err := m.DB.GetAssignment(ctx, asgID); err == nil {
				pid := ""
				if a, err := m.DB.GetAgent(ctx, asg.AgentID); err == nil {
					pid = a.ProjectID
				}
				m.Bus.Publish("assignment.updated", asg.AgentID, pid, events.AssignmentUpdated{ID: asg.ID, AgentID: asg.AgentID, State: asg.State})
			}
		case "task":
			if c.Kind == "del" || c.AgentID == "" {
				continue
			}
			if t, err := m.DB.GetTask(ctx, c.PK); err == nil {
				pid := ""
				if a, err := m.DB.GetAgent(ctx, t.AgentID); err == nil {
					pid = a.ProjectID
				}
				m.Bus.Publish("task.updated", t.AgentID, pid, events.TaskUpdate{TaskID: t.ID, State: t.State, ExitCode: t.ExitCode, NodeID: t.NodeID})
			}
		case "account_usage":
			accID, _, _ := strings.Cut(c.PK, "/")
			if !seen["u"+accID] {
				seen["u"+accID] = true
				m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: accID})
			}
		case "account_node":
			accID, _, _ := strings.Cut(c.PK, "/")
			if !seen["n"+accID] {
				seen["n"+accID] = true
				m.Bus.Publish("account.updated", "", "", events.AccountUpdated{ID: accID})
			}
		case "backlog_item", "backlog_dep", "backlog_claim": // the board is re-read once per project
			backlog = true
			pid := c.ProjectID
			if pid == "" {
				pid = m.DB.BacklogProjectOf(ctx, c.Table, c.PK)
			}
			if pid != "" && !seen["b"+pid] {
				seen["b"+pid] = true
				backlogProjects = append(backlogProjects, pid)
			}
		case "project_replica", "worktree":
			if c.ProjectID != "" && !seen["p"+c.ProjectID] {
				seen["p"+c.ProjectID] = true
				if p, err := m.DB.GetProject(ctx, c.ProjectID); err == nil {
					m.Bus.Publish("project.updated", "", p.ID, p)
				}
			}
		}
	}
	if backlog {
		m.handleLostClaims(ctx) // the log may say one of this node's claims lost
		for _, pid := range backlogProjects {
			m.publishBacklog(ctx, pid)
		}
	}
	if len(chs) > 0 {
		m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{Kind: "ops"})
	}
}

// nudgeOnLocalOps tells the peers when this node wrote new ops since the last look (called from the scheduler tick).
func (m *Manager) nudgeOnLocalOps() {
	seq, err := m.DB.LocalSeq(m.ctx)
	if err != nil {
		return
	}
	m.sy.mu.Lock()
	changed := seq != m.sy.nudgedSeq
	m.sy.nudgedSeq = seq
	m.sy.mu.Unlock()
	if changed {
		m.nudgePeers()
	}
}

// compactOps runs the oplog compaction (hourly from the scheduler).
func (m *Manager) compactOps() {
	if n, err := m.DB.SyncCompact(m.ctx, store.Now()); err != nil {
		slog.Warn("oplog compaction", "err", err)
	} else if n > 0 {
		slog.Info("oplog compaction", "dropped", n)
	}
}
