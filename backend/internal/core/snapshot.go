package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"net/url"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Snapshot sync (docs/sync.md stage 4a): the pulling side and ServeSnapshot.

const (
	snapBatch    = 500
	snapMaxBytes = 1 << 20
	snapMaxAge   = 24 * 3600 * 1000 // a half-done snapshot older than this starts over
)

// ServeSnapshot is GET /mesh/snapshot.
func (m *Manager) ServeSnapshot(ctx context.Context, table, after string, limit int) ([]store.SnapRow, string, bool, error) {
	if limit <= 0 || limit > snapBatch {
		limit = snapBatch
	}
	known := false
	for _, t := range store.SnapshotTables() {
		known = known || t == table
	}
	if !known {
		return nil, "", false, fmt.Errorf("%w: unknown table", ErrBadRequest)
	}
	return m.DB.SnapshotPage(ctx, table, after, limit, snapMaxBytes)
}

// snapshotFrom copies the current state of every synced table from a peer (resumable), then moves the cursors of
// `origins` to the heads the peer reported before the scan, so the normal op pull continues from there. Rows an op
// changed during the scan are re-applied by those ops (apply is idempotent).
func (m *Manager) snapshotFrom(ctx context.Context, n store.Node, heads map[string]store.OriginRange, origins []string) error {
	st, err := m.DB.GetSnapshot(ctx, n.ID)
	if err != nil {
		return err
	}
	if st != nil {
		ok := store.Now()-st.StartedAt < snapMaxAge
		for _, o := range origins {
			saved, has := st.Origins[o]
			ok = ok && has && heads[o].Min <= saved+1 // the ops after the saved head must still exist
		}
		if !ok {
			st = nil
		}
	}
	if st == nil {
		st = &store.SnapshotState{Origins: map[string]int64{}, StartedAt: store.Now()}
		for _, o := range origins {
			st.Origins[o] = heads[o].Max
		}
	}
	m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{NodeID: n.ID, Kind: "snapshot"})
	tables := store.SnapshotTables()
	start := 0
	for i, t := range tables {
		if t == st.Table {
			start = i
		}
	}
	if start == 0 {
		st.LastPK = ""
	}
	for i := start; i < len(tables); i++ {
		st.Table = tables[i]
		if err := m.snapshotTable(ctx, n, st, tables[i]); err != nil {
			return fmt.Errorf("snapshot of %s: %w", tables[i], err)
		}
		if i+1 < len(tables) {
			st.Table, st.LastPK = tables[i+1], ""
			if err := m.DB.SaveSnapshot(ctx, n.ID, *st); err != nil {
				return err
			}
		}
	}
	for o, seq := range st.Origins {
		if err := m.DB.AdvanceCursor(ctx, o, seq); err != nil {
			return err
		}
	}
	m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{NodeID: n.ID, Kind: "snapshot"})
	return m.DB.DropSnapshot(ctx, n.ID)
}

func (m *Manager) snapshotTable(ctx context.Context, n store.Node, st *store.SnapshotState, table string) error {
	after := st.LastPK
	var seen map[string]bool // for the sweep: only when this run saw the whole table
	if after == "" {
		seen = map[string]bool{}
	}
	var failed []store.SnapRow
	for {
		q := url.Values{"table": {table}, "after": {after}, "limit": {fmt.Sprint(snapBatch)}}
		resp, err := m.peerReq(ctx, n.ID, "GET", "/mesh/snapshot?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		var page struct {
			Rows []store.SnapRow `json:"rows"`
			Next string          `json:"next"`
			More bool            `json:"more"`
		}
		code := resp.StatusCode
		ok := code == 200 && json.NewDecoder(resp.Body).Decode(&page) == nil
		resp.Body.Close()
		if code == 400 {
			return nil // a table this peer does not know (newer node)
		}
		if !ok {
			return fmt.Errorf("peer answered %d to /mesh/snapshot", code)
		}
		for _, r := range page.Rows {
			if seen != nil {
				seen[r.PK] = true
			}
		}
		ch, bad, err := m.DB.ApplySnapshot(ctx, n.ID, table, page.Rows, store.Now())
		if err != nil {
			return err
		}
		failed = append(failed, bad...)
		m.publishSnapshotChanges(ctx, ch)
		st.Rows += int64(len(page.Rows))
		if page.Next != "" {
			after = page.Next
		}
		st.LastPK = after
		if page.More {
			if err := m.DB.SaveSnapshot(ctx, n.ID, *st); err != nil {
				return err
			}
			continue
		}
		break
	}
	if len(failed) > 0 { // a parent row may have arrived on a later page
		ch, bad, err := m.DB.ApplySnapshot(ctx, n.ID, table, failed, store.Now())
		if err != nil {
			return err
		}
		m.publishSnapshotChanges(ctx, ch)
		if len(bad) > 0 {
			st.LastPK = ""
			m.DB.SaveSnapshot(ctx, n.ID, *st)
			return fmt.Errorf("%d rows could not be applied (first: %s)", len(bad), bad[0].PK)
		}
	}
	if seen != nil {
		ch, err := m.DB.SweepOwned(ctx, table, n.ID, seen)
		if err != nil {
			return err
		}
		m.publishSnapshotChanges(ctx, ch)
	}
	return nil
}

// publishSnapshotChanges is publishChanges without the per-message events: a snapshot can carry a whole
// transcript history, the UI reloads transcripts on sync.updated.
func (m *Manager) publishSnapshotChanges(ctx context.Context, chs []store.Change) {
	keep := chs[:0:0]
	for _, c := range chs {
		if c.Table != "message" && c.Table != "cat_message" {
			keep = append(keep, c)
		}
	}
	m.publishChanges(ctx, keep)
}
