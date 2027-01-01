package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// The backlog claim log (docs/design/sync-node-local-state.md "Claims", docs/sync.md "Shared backlog (slice 2)").
// Every change of a backlog item's claim status appends an entry whose parent is the item's current head. The
// entries are owned rows (their node_id wrote them) and sync without conflict; the conflict is resolved when the log
// is read: from the roots, the child with the lowest (hlc, node_id) wins, and the last winner is the head. The claim
// columns of backlog_item (status, claimed_by, work_item_id, claimed_at, done_at, claim_head) are node-local and
// materialised from the head, so every node that holds the same entries shows the same claim, whatever the order
// they arrived in.

// ClaimEntry is one row of backlog_claim.
type ClaimEntry struct {
	ID         string
	ItemID     string
	ParentID   string // "" = a root
	Kind       string // claim | release | done | cancel | reopen
	AgentID    string
	WorkItemID string
	NodeID     string
	HLC        string
	At         int64
	Lost       int
}

// LostClaim is a claim, or a user's cancel, that lost to an earlier entry (BacklogItem.lost_claims).
type LostClaim struct {
	// Kind is claim (a Purrvisor's claim) or cancel (the user's cancel, agent_id ""): what did not take effect.
	Kind      string `json:"kind"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	NodeID    string `json:"node_id"`
	At        int64  `json:"at"`
}

// claimBefore is the sibling order: the lower (hlc, node_id) wins.
func claimBefore(a, b ClaimEntry) bool {
	if a.HLC != b.HLC {
		return a.HLC < b.HLC
	}
	if a.NodeID != b.NodeID {
		return a.NodeID < b.NodeID
	}
	return a.ID < b.ID
}

// ResolveClaims returns the winning path of an item's log, root first; its last entry is the head (none = open). It
// is a pure function of the set of entries: the order they are given in does not matter. An entry whose parent is
// not (yet) present hangs off nothing and cannot win.
func ResolveClaims(entries []ClaimEntry) []ClaimEntry {
	children := map[string][]ClaimEntry{}
	for _, e := range entries {
		children[e.ParentID] = append(children[e.ParentID], e)
	}
	var path []ClaimEntry
	seen := map[string]bool{}
	cur := ""
	for {
		kids := children[cur]
		if len(kids) == 0 {
			return path
		}
		best := kids[0]
		for _, k := range kids[1:] {
			if claimBefore(k, best) {
				best = k
			}
		}
		if seen[best.ID] { // only a forged log can loop
			return path
		}
		seen[best.ID] = true
		path = append(path, best)
		cur = best.ID
	}
}

// claimState is what the head says about the claim columns.
type claimState struct {
	Status              string
	ClaimedBy, WorkItem string
	ClaimedAt, DoneAt   int64
	Head                string
}

func stateOfPath(path []ClaimEntry) claimState {
	s := claimState{Status: "open"}
	if len(path) == 0 {
		return s
	}
	head := path[len(path)-1]
	s.Head = head.ID
	switch head.Kind {
	case "claim":
		s.Status, s.ClaimedBy, s.WorkItem, s.ClaimedAt = "claimed", head.AgentID, head.WorkItemID, head.At
	case "done":
		s.Status, s.DoneAt = "done", head.At
		if len(path) > 1 && path[len(path)-2].Kind == "claim" { // the claim it finished keeps its claimer
			c := path[len(path)-2]
			s.ClaimedBy, s.WorkItem, s.ClaimedAt = c.AgentID, c.WorkItemID, c.At
		}
	case "cancel":
		s.Status = "cancelled"
	}
	return s
}

// lostClaimEntries are the claim entries that are not on the winning path. Once off it, an entry never returns:
// siblings only accumulate, so a fork's winner can only be replaced by an even earlier entry.
func lostClaimEntries(entries, path []ClaimEntry) []ClaimEntry {
	on := map[string]bool{}
	for _, e := range path {
		on[e.ID] = true
	}
	var out []ClaimEntry
	for _, e := range entries {
		if e.Kind == "claim" && !on[e.ID] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return claimBefore(out[i], out[j]) })
	return out
}

// lostListed are the entries BacklogItem.lost_claims lists: every claim and every cancel off the winning path (the
// user's cancel that lost to a claim, or that followed a claim that lost, did not take effect).
func lostListed(entries, path []ClaimEntry) []ClaimEntry {
	on := map[string]bool{}
	for _, e := range path {
		on[e.ID] = true
	}
	var out []ClaimEntry
	for _, e := range entries {
		if (e.Kind == "claim" || e.Kind == "cancel") && !on[e.ID] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return claimBefore(out[i], out[j]) })
	return out
}

// winnerOver is the winning-path entry that beat the branch a lost entry is on (the path's entry at the fork).
func winnerOver(entries, path []ClaimEntry, lost ClaimEntry) (ClaimEntry, bool) {
	byID := map[string]ClaimEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	onParent := map[string]ClaimEntry{} // parent id -> the path entry below it
	for _, e := range path {
		onParent[e.ParentID] = e
	}
	cur := lost
	for i := 0; i <= len(entries); i++ {
		if w, ok := onParent[cur.ParentID]; ok && w.ID != cur.ID {
			return w, true
		}
		p, ok := byID[cur.ParentID]
		if !ok {
			return ClaimEntry{}, false
		}
		cur = p
	}
	return ClaimEntry{}, false
}

const claimCols = `id,item_id,COALESCE(parent_id,''),kind,agent_id,work_item_id,node_id,hlc,at,lost`

func scanClaims(rows *sql.Rows) ([]ClaimEntry, error) {
	defer rows.Close()
	var out []ClaimEntry
	for rows.Next() {
		var e ClaimEntry
		if err := rows.Scan(&e.ID, &e.ItemID, &e.ParentID, &e.Kind, &e.AgentID, &e.WorkItemID, &e.NodeID, &e.HLC, &e.At, &e.Lost); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func claimsOf(ctx context.Context, q queryer, itemID string) ([]ClaimEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+claimCols+` FROM backlog_claim WHERE item_id=?`, itemID)
	if err != nil {
		return nil, err
	}
	return scanClaims(rows)
}

// ClaimLog returns an item's log entries (tests, diagnostics).
func (db *DB) ClaimLog(ctx context.Context, itemID string) ([]ClaimEntry, error) {
	return claimsOf(ctx, db, itemID)
}

// selfNodeSQL is the id this node writes into the log (its sync origin; the self node row before sync is set up).
const selfNodeSQL = `COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'')`

// materialiseClaims rewrites the claim columns of the items from their logs and marks this node's claims that lost
// (lost 0 -> 1; the core then cancels or unlinks their work items and tells the claimer). It writes only node-local
// columns, so it emits no op. Idempotent.
func materialiseClaims(ctx context.Context, q queryer, itemIDs []string) error {
	var self string
	if err := q.QueryRowContext(ctx, `SELECT `+selfNodeSQL).Scan(&self); err != nil {
		return err
	}
	done := map[string]bool{}
	for _, id := range itemIDs {
		if done[id] {
			continue
		}
		done[id] = true
		entries, err := claimsOf(ctx, q, id)
		if err != nil {
			return err
		}
		path := ResolveClaims(entries)
		s := stateOfPath(path)
		if _, err := q.ExecContext(ctx, `UPDATE backlog_item SET status=?1, claimed_by=?2, work_item_id=?3, claimed_at=?4, done_at=?5, claim_head=?6
			WHERE id=?7 AND (status IS NOT ?1 OR claimed_by IS NOT ?2 OR work_item_id IS NOT ?3 OR claimed_at IS NOT ?4 OR done_at IS NOT ?5 OR claim_head IS NOT ?6)`,
			s.Status, nullStr(s.ClaimedBy), nullStr(s.WorkItem), s.ClaimedAt, s.DoneAt, nullStr(s.Head), id); err != nil {
			return err
		}
		if self == "" {
			continue
		}
		for _, e := range lostClaimEntries(entries, path) {
			if e.NodeID == self && e.Lost == 0 {
				if _, err := q.ExecContext(ctx, `UPDATE backlog_claim SET lost=1 WHERE id=? AND lost=0`, e.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// MaterialiseAllClaims rebuilds the claim columns of every backlog item from the log (startup; cheap).
func (db *DB) MaterialiseAllClaims(ctx context.Context) error {
	rows, err := db.QueryContext(ctx, `SELECT id FROM backlog_item`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := materialiseClaims(ctx, tx, ids); err != nil {
		return err
	}
	return tx.Commit()
}

// appendClaimTx appends a local entry to an item's log as the child of its current head, stamped with this node's
// clock, and materialises the item (a local append always becomes the head). Returns the entry id.
func appendClaimTx(ctx context.Context, q queryer, itemID, kind, agentID, workID string) (string, error) {
	if _, err := q.ExecContext(ctx, `UPDATE sync_state SET ms=MAX(ms,`+nowMS+`), ctr=CASE WHEN `+nowMS+`>ms THEN 0 ELSE ctr+1 END WHERE id=1`); err != nil {
		return "", err
	}
	var node, hlc string
	var head sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT n.id, printf('%013d-%04d-%s',s.ms,s.ctr,n.id), b.claim_head FROM sync_state s, (SELECT `+selfNodeSQL+` AS id) n, backlog_item b WHERE s.id=1 AND b.id=?`, itemID).Scan(&node, &hlc, &head); err != nil {
		return "", notFound(err)
	}
	id := NewID()
	if _, err := q.ExecContext(ctx, `INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, itemID, head, kind, agentID, workID, node, hlc, Now()); err != nil {
		return "", err
	}
	return id, materialiseClaims(ctx, q, []string{itemID})
}

// claimAfterApply is the AfterApply hook of backlog_item and backlog_claim: it materialises every item the page
// touched (pks are item ids, or entry ids that name their item).
//
// An entry whose item was deleted here (the item is gone and has a tombstone) is dropped: the claimer wrote it before
// the delete reached its node, and the delete wins (the claimer's node cancels or unlinks its work item when the
// delete arrives there). Dropping it before the commit keeps the deferred foreign key from failing the page, so the
// op is not parked. An entry whose item has not arrived yet (no tombstone) still fails and is retried.
func claimAfterApply(table string) func(ctx context.Context, c *sql.Conn, pks []string) error {
	return func(ctx context.Context, c *sql.Conn, pks []string) error {
		items := pks
		if table == "backlog_claim" {
			items = nil
			for _, pk := range pks {
				var it string
				if err := c.QueryRowContext(ctx, `SELECT item_id FROM backlog_claim WHERE id=?`, pk).Scan(&it); err != nil {
					continue
				}
				var one int
				if c.QueryRowContext(ctx, `SELECT 1 FROM backlog_item WHERE id=?`, it).Scan(&one) == nil {
					items = append(items, it)
					continue
				}
				if tomb, err := clockOf(ctx, c, "backlog_item", it, "_deleted"); err != nil {
					return err
				} else if tomb != "" {
					if _, err := c.ExecContext(ctx, `DELETE FROM backlog_claim WHERE id=?`, pk); err != nil {
						return err
					}
				}
			}
		}
		var live []string
		for _, id := range items {
			var one int
			if c.QueryRowContext(ctx, `SELECT 1 FROM backlog_item WHERE id=?`, id).Scan(&one) == nil {
				live = append(live, id)
			}
		}
		return materialiseClaims(ctx, c, live)
	}
}

// checkClaimEntry is the BeforePut of backlog_claim. A received entry is untrusted: it is refused (parked as
// rejected) when its hlc was not issued by its writer, when it would rewrite an existing entry (entries never
// change, and the owner of a put is otherwise read from the incoming row), or when a claim, or the release or done
// of a claimer's work item, comes from a node that does not run that Purrvisor. An unknown Purrvisor is an error
// (retried: its agent row may still be on its way).
func checkClaimEntry(ctx context.Context, c *sql.Conn, pk string, cols map[string]any) error {
	str := func(k string) string { s, _ := cols[k].(string); return s }
	node, kind, agent := str("node_id"), str("kind"), str("agent_id")
	if node == "" || !strings.HasSuffix(str("hlc"), "-"+node) {
		return fmt.Errorf("%w: claim entry %s has an hlc that %s did not issue", errNotOwner, pk, node)
	}
	switch kind {
	case "claim", "release", "done", "cancel", "reopen":
	default:
		return fmt.Errorf("%w: claim entry %s has kind %q", errNotOwner, pk, kind)
	}
	var had string
	switch err := c.QueryRowContext(ctx, `SELECT node_id FROM backlog_claim WHERE id=?`, pk).Scan(&had); {
	case err == nil && had != node:
		return fmt.Errorf("%w: claim entry %s belongs to %s", errNotOwner, pk, had)
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if kind == "claim" && agent == "" {
		return fmt.Errorf("%w: claim entry %s names no Purrvisor", errNotOwner, pk)
	}
	if agent == "" || (kind != "claim" && kind != "release" && kind != "done") {
		return nil // the user's cancel, reopen or done: any node
	}
	var owner string
	switch err := c.QueryRowContext(ctx, `SELECT node_id FROM agent WHERE id=?`, agent).Scan(&owner); {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("claim entry %s: Purrvisor %s not known yet", pk, agent)
	case err != nil:
		return err
	}
	if owner != node {
		return fmt.Errorf("%w: %s does not run Purrvisor %s (%s does), so it cannot %s for it", errNotOwner, node, agent, owner, kind)
	}
	return nil
}

// lostClaimsOf lists the claims and cancels of an item that lost (lostListed), with the claimers' names.
func lostClaimsOf(ctx context.Context, q queryer, entries []ClaimEntry) ([]LostClaim, error) {
	out := []LostClaim{}
	for _, e := range lostListed(entries, ResolveClaims(entries)) {
		var name string
		if e.AgentID != "" {
			q.QueryRowContext(ctx, `SELECT name FROM agent WHERE id=?`, e.AgentID).Scan(&name)
		}
		out = append(out, LostClaim{Kind: e.Kind, AgentID: e.AgentID, AgentName: name, NodeID: e.NodeID, At: e.At})
	}
	return out, nil
}

// PendingLostClaim is this node's claim that lost, still to be handled (see HandleLostClaim).
type PendingLostClaim struct {
	EntryID, ItemID, ProjectID, Title string
	AgentID, WorkItemID               string
	// the entry that won over it: a claim (WinnerAgentID set) or the user's cancel / done
	WinnerKind, WinnerAgentID, WinnerAgentName, WinnerNodeID string
	// what happened to the loser's work item: cancelled (it was queued or saved), unlinked (active or waiting; it
	// keeps running but no longer finishes the backlog item) or gone (already finished or deleted)
	Outcome string
	// ItemDeleted: the claim did not lose to another entry, its backlog item was deleted (by WinnerNodeID, the node
	// whose tombstone it is; Winner* agent fields are empty). See HandleGoneClaim.
	ItemDeleted bool
}

// LostClaimsToHandle lists the entries marked lost (1) by the materialiser.
func (db *DB) LostClaimsToHandle(ctx context.Context) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM backlog_claim WHERE lost=1 ORDER BY hlc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// LostClaimReason is the blocked_reason of a work item cancelled because its claim lost.
func LostClaimReason(winner, node string) string {
	return "claim lost to " + winner + " on " + node
}

// HandleLostClaim acts on one of this node's lost claims, in one transaction: a queued or saved work item is
// cancelled WITHOUT the queue hold (and without a release entry: the claim is already off the winning path), an
// active or waiting one is left alone (it is simply no longer linked). The entry is marked handled (2), so the
// claimer is told once. ok=false when there was nothing to handle (already handled).
func (db *DB) HandleLostClaim(ctx context.Context, entryID string) (p PendingLostClaim, ok bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return p, false, err
	}
	defer tx.Rollback()
	var lost int
	if err := tx.QueryRowContext(ctx, `SELECT item_id,agent_id,work_item_id,lost FROM backlog_claim WHERE id=?`, entryID).Scan(&p.ItemID, &p.AgentID, &p.WorkItemID, &lost); err != nil {
		return p, false, notFound(err)
	}
	if lost != 1 {
		return p, false, nil
	}
	p.EntryID = entryID
	tx.QueryRowContext(ctx, `SELECT project_id,title FROM backlog_item WHERE id=?`, p.ItemID).Scan(&p.ProjectID, &p.Title)
	entries, err := claimsOf(ctx, tx, p.ItemID)
	if err != nil {
		return p, false, err
	}
	var me ClaimEntry
	for _, e := range entries {
		if e.ID == entryID {
			me = e
		}
	}
	if w, found := winnerOver(entries, ResolveClaims(entries), me); found {
		p.WinnerKind, p.WinnerAgentID, p.WinnerNodeID = w.Kind, w.AgentID, w.NodeID
		if w.AgentID != "" {
			tx.QueryRowContext(ctx, `SELECT name FROM agent WHERE id=?`, w.AgentID).Scan(&p.WinnerAgentName)
		}
	}
	winner := p.WinnerAgentName
	switch {
	case winner == "" && p.WinnerAgentID != "":
		winner = p.WinnerAgentID
	case winner == "" && p.WinnerKind != "":
		winner = "a " + p.WinnerKind + " by the user"
	case winner == "":
		winner = "an earlier change"
	}
	nn := p.WinnerNodeID
	var name string
	if tx.QueryRowContext(ctx, `SELECT name FROM node WHERE id=?`, nn).Scan(&name) == nil && name != "" {
		nn = name
	}
	if p.Outcome, err = settleClaimWork(ctx, tx, p.WorkItemID, LostClaimReason(winner, nn)); err != nil {
		return p, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE backlog_claim SET lost=2 WHERE id=?`, entryID); err != nil {
		return p, false, err
	}
	return p, true, tx.Commit()
}

// settleClaimWork ends the link between a claim that no longer holds its backlog item and the claim's work item on
// this node: a queued or saved one is cancelled WITHOUT the queue hold (reason = its blocked_reason), an active or
// waiting one is left alone (nothing links it any more). Returns the outcome: cancelled, unlinked or gone.
func settleClaimWork(ctx context.Context, tx *sql.Tx, workID, reason string) (string, error) {
	var state string
	err := tx.QueryRowContext(ctx, `SELECT state FROM work_item WHERE id=? AND `+LocalAgentSQL("work_item.agent_id"), workID).Scan(&state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "gone", nil
	case err != nil:
		return "", err
	case state == "queued" || state == "saved":
		if _, err := tx.ExecContext(ctx, `UPDATE work_item SET state='cancelled', blocked_reason=?, completed_at=? WHERE id=? AND state=?`,
			reason, Now(), workID, state); err != nil {
			return "", err
		}
		return "cancelled", nil
	case state == "active" || state == "waiting":
		return "unlinked", nil
	}
	return "gone", nil
}

// GoneClaimReason is the blocked_reason of a work item cancelled because its backlog item was deleted.
func GoneClaimReason(node string) string {
	return "backlog item deleted on " + node
}

// GoneClaimsToHandle lists this node's claims whose backlog item was deleted (recorded by the backlog_item delete
// trigger, migration 202701011700), oldest first.
func (db *DB) GoneClaimsToHandle(ctx context.Context) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT entry_id FROM backlog_claim_gone ORDER BY at, entry_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// HandleGoneClaim acts on one of this node's claims whose backlog item was deleted, in one transaction, like a lost
// claim: its queued or saved work item is cancelled without the queue hold, an active or waiting one is left
// running, unlinked (the item is gone, so nothing completes). The record is removed, so the claimer is told once.
// WinnerNodeID is the node that deleted the item (read from the item's tombstone; this node when it has none).
// ok=false when there was nothing to handle.
func (db *DB) HandleGoneClaim(ctx context.Context, entryID string) (p PendingLostClaim, ok bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return p, false, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT item_id,project_id,title,agent_id,work_item_id FROM backlog_claim_gone WHERE entry_id=?`, entryID).
		Scan(&p.ItemID, &p.ProjectID, &p.Title, &p.AgentID, &p.WorkItemID); errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	} else if err != nil {
		return p, false, err
	}
	p.EntryID, p.ItemDeleted = entryID, true
	var tomb string
	tx.QueryRowContext(ctx, `SELECT hlc FROM crdt_clock WHERE tbl='backlog_item' AND pk=? AND col='_deleted'`, p.ItemID).Scan(&tomb)
	if i := strings.LastIndexByte(tomb, '-'); i >= 0 {
		p.WinnerNodeID = tomb[i+1:]
	} else {
		tx.QueryRowContext(ctx, `SELECT `+selfNodeSQL).Scan(&p.WinnerNodeID)
	}
	nn := p.WinnerNodeID
	var name string
	if tx.QueryRowContext(ctx, `SELECT name FROM node WHERE id=?`, nn).Scan(&name) == nil && name != "" {
		nn = name
	}
	if p.Outcome, err = settleClaimWork(ctx, tx, p.WorkItemID, GoneClaimReason(nn)); err != nil {
		return p, false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM backlog_claim_gone WHERE entry_id=?`, entryID); err != nil {
		return p, false, err
	}
	return p, true, tx.Commit()
}

// BacklogProjectOf is the project of a backlog row named by a Change ("" when it is gone): an item id, a dependency
// "item/dep" or a claim entry id.
func (db *DB) BacklogProjectOf(ctx context.Context, table, pk string) string {
	var q string
	switch table {
	case "backlog_item":
		q = `SELECT project_id FROM backlog_item WHERE id=?`
	case "backlog_dep":
		pk, _, _ = strings.Cut(pk, "/")
		q = `SELECT project_id FROM backlog_item WHERE id=?`
	case "backlog_claim":
		q = `SELECT b.project_id FROM backlog_claim c JOIN backlog_item b ON b.id=c.item_id WHERE c.id=?`
	default:
		return ""
	}
	var p string
	db.QueryRowContext(ctx, q, pk).Scan(&p)
	return p
}
