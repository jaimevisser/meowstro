package store

import "context"

// TurnUsage is one turn's token totals (no content).
type TurnUsage struct {
	AgentID, SessionID, Model            string
	Input, Output, CacheRead, CacheWrite int64
	Credits                              *float64 // AI credits of the turn; nil = not reported / unknown
	CreditsNano                          int64    // with Credits != nil: the session's new cumulative baseline
	ContextWindow                        int64    // the model's context window when the provider reports it; 0 = unknown (keeps the stored value)
}

// RecordTurnUsage stores one turn_usage row and sets the session's context size (the last call's total input).
// A turn that reports no context (0, e.g. Claude's /compact) keeps the size the session already had.
func (db *DB) RecordTurnUsage(ctx context.Context, u TurnUsage, contextTokens int64) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO turn_usage(id,agent_id,session_id,ts,input,output,cache_read,cache_write,model,credits) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		NewID(), u.AgentID, u.SessionID, Now(), u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Model, u.Credits); err != nil {
		return err
	}
	if u.Credits != nil {
		if _, err := db.ExecContext(ctx, `UPDATE session SET credits_nano=? WHERE id=?`, u.CreditsNano, u.SessionID); err != nil {
			return err
		}
	}
	if u.ContextWindow > 0 {
		if _, err := db.ExecContext(ctx, `UPDATE session SET context_window=? WHERE id=?`, u.ContextWindow, u.SessionID); err != nil {
			return err
		}
	}
	if contextTokens <= 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `UPDATE session SET context_tokens=? WHERE id=?`, contextTokens, u.SessionID)
	return err
}

// PruneTurnUsage deletes turn_usage rows older than the cutoff (unix ms).
func (db *DB) PruneTurnUsage(ctx context.Context, before int64) (int64, error) {
	r, err := db.ExecContext(ctx, `DELETE FROM turn_usage WHERE ts<?`, before)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// SetSessionContext sets a session's context size.
func (db *DB) SetSessionContext(ctx context.Context, sessionID string, contextTokens int64) error {
	_, err := db.ExecContext(ctx, `UPDATE session SET context_tokens=? WHERE id=?`, contextTokens, sessionID)
	return err
}
