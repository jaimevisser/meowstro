package store

import (
	"context"
	"database/sql"
	"errors"
)

// CatRef identifies a cat in a message; resolved at read time, so it also works for ended/archived cats.
type CatRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AvatarSeed string `json:"avatar_seed"`
	Kind       string `json:"kind"`
}

// CatMessage is one cat-to-cat message.
type CatMessage struct {
	ID            string   `json:"id"`
	From          CatRef   `json:"from"`
	To            CatRef   `json:"to"`
	Kind          string   `json:"kind"`
	Text          string   `json:"text"`
	ReplyTo       string   `json:"reply_to"`
	ChatMessageID string   `json:"chat_message_id"`
	CreatedAt     int64    `json:"created_at"`
	CC            []CatRef `json:"cc"` // supervising Purrvisors that see a copy (not the sender or recipient); always an array
}

// CatMessageKinds are the valid values of CatMessage.Kind.
var CatMessageKinds = map[string]bool{"prompt": true, "answer": true, "question": true, "report": true, "review": true, "note": true, "flag": true}

const catMessageSelect = `SELECT c.id,c.from_agent_id,f.name,f.avatar_seed,f.kind,c.to_agent_id,t.name,t.avatar_seed,t.kind,
	c.kind,c.text,COALESCE(c.reply_to,''),COALESCE(c.chat_message_id,''),c.created_at
	FROM cat_message c JOIN agent f ON f.id=c.from_agent_id JOIN agent t ON t.id=c.to_agent_id`

func scanCatMessage(r interface{ Scan(...any) error }) (CatMessage, error) {
	var m CatMessage
	err := r.Scan(&m.ID, &m.From.ID, &m.From.Name, &m.From.AvatarSeed, &m.From.Kind, &m.To.ID, &m.To.Name, &m.To.AvatarSeed, &m.To.Kind,
		&m.Kind, &m.Text, &m.ReplyTo, &m.ChatMessageID, &m.CreatedAt)
	m.CC = []CatRef{}
	return m, err
}

// AddCatMessage stores a cat message (m.ID and m.CreatedAt are set, CreatedAt from the caller when it is not 0:
// the core passes the node clock's time so the rate window and the stamp agree) and returns it with names resolved.
func (db *DB) AddCatMessage(ctx context.Context, m CatMessage) (CatMessage, error) {
	return db.AddCatMessageCC(ctx, m, nil)
}

// AddCatMessageCC is AddCatMessage plus supervisor copies for the given agent ids.
func (db *DB) AddCatMessageCC(ctx context.Context, m CatMessage, cc []string) (CatMessage, error) {
	if m.ID == "" {
		m.ID = NewID()
	}
	if m.CreatedAt == 0 {
		m.CreatedAt = Now()
	}
	_, err := db.ExecContext(ctx, `INSERT INTO cat_message(id,from_agent_id,to_agent_id,kind,text,reply_to,chat_message_id,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		m.ID, m.From.ID, m.To.ID, m.Kind, m.Text, nullStr(m.ReplyTo), nullStr(m.ChatMessageID), m.CreatedAt)
	if err != nil {
		return CatMessage{}, err
	}
	for _, id := range cc {
		if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO cat_message_cc(message_id,agent_id) VALUES(?,?)`, m.ID, id); err != nil {
			return CatMessage{}, err
		}
	}
	return db.GetCatMessage(ctx, m.ID)
}

func (db *DB) GetCatMessage(ctx context.Context, id string) (CatMessage, error) {
	m, err := scanCatMessage(db.QueryRowContext(ctx, catMessageSelect+` WHERE c.id=?`, id))
	if err != nil {
		return m, notFound(err)
	}
	items := []CatMessage{m}
	if err := db.loadCC(ctx, items); err != nil {
		return m, err
	}
	return items[0], nil
}

// ListCatMessages returns the messages to and from an agent, newest first. with, kind and before (a cat message id) are optional filters.
func (db *DB) ListCatMessages(ctx context.Context, agentID, with, kind, before string, limit int) ([]CatMessage, error) {
	q := catMessageSelect + ` WHERE (c.from_agent_id=? OR c.to_agent_id=? OR EXISTS (SELECT 1 FROM cat_message_cc x WHERE x.message_id=c.id AND x.agent_id=?))`
	args := []any{agentID, agentID, agentID}
	if with != "" {
		q += ` AND (c.from_agent_id=? OR c.to_agent_id=?)`
		args = append(args, with, with)
	}
	if kind != "" {
		q += ` AND c.kind=?`
		args = append(args, kind)
	}
	if before != "" {
		q += ` AND c.id<?`
		args = append(args, before)
	}
	q += ` ORDER BY c.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CatMessage{}
	for rows.Next() {
		m, err := scanCatMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, db.loadCC(ctx, out)
}

// loadCC fills the CC refs of the given messages.
func (db *DB) loadCC(ctx context.Context, items []CatMessage) error {
	if len(items) == 0 {
		return nil
	}
	idx := map[string]int{}
	args := make([]any, 0, len(items))
	marks := ""
	for i, it := range items {
		idx[it.ID] = i
		args = append(args, it.ID)
		if i > 0 {
			marks += ","
		}
		marks += "?"
	}
	rows, err := db.QueryContext(ctx, `SELECT x.message_id,a.id,a.name,a.avatar_seed,a.kind FROM cat_message_cc x JOIN agent a ON a.id=x.agent_id
		WHERE x.message_id IN (`+marks+`) ORDER BY a.name`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid string
		var r CatRef
		if err := rows.Scan(&mid, &r.ID, &r.Name, &r.AvatarSeed, &r.Kind); err != nil {
			return err
		}
		items[idx[mid]].CC = append(items[idx[mid]].CC, r)
	}
	return rows.Err()
}

// CountCatMessagesFrom counts the messages an agent sent since the given unix ms time.
func (db *DB) CountCatMessagesFrom(ctx context.Context, agentID string, since int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cat_message WHERE from_agent_id=? AND created_at>=?`, agentID, since).Scan(&n)
	return n, err
}

// ---------- loop guard: pairs of peer cats ----------

// CatPair is the loop-guard state of two peer cats (A < B by id).
type CatPair struct {
	A, B   string
	Count  int
	Paused bool
	FeedID string
}

func pairKey(x, y string) (string, string) {
	if x < y {
		return x, y
	}
	return y, x
}

// GetCatPair returns the state of a pair (zero values when they never exchanged messages).
func (db *DB) GetCatPair(ctx context.Context, x, y string) (CatPair, error) {
	a, b := pairKey(x, y)
	p := CatPair{A: a, B: b}
	var feed sql.NullString
	err := db.QueryRowContext(ctx, `SELECT count,paused,feed_id FROM cat_pair WHERE a_id=? AND b_id=?`, a, b).Scan(&p.Count, &p.Paused, &feed)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	p.FeedID = feed.String
	return p, err
}

// BumpCatPair counts one more message between two peers and returns the new count.
func (db *DB) BumpCatPair(ctx context.Context, x, y string) (int, error) {
	a, b := pairKey(x, y)
	var n int
	err := db.QueryRowContext(ctx, `INSERT INTO cat_pair(a_id,b_id,count,updated_at) VALUES(?,?,1,?)
		ON CONFLICT(a_id,b_id) DO UPDATE SET count=count+1, updated_at=excluded.updated_at RETURNING count`, a, b, Now()).Scan(&n)
	return n, err
}

// PauseCatPair pauses a pair and links the Hairball asking the user what to do.
func (db *DB) PauseCatPair(ctx context.Context, x, y, feedID string) error {
	a, b := pairKey(x, y)
	_, err := db.ExecContext(ctx, `UPDATE cat_pair SET paused=1, feed_id=?, updated_at=? WHERE a_id=? AND b_id=?`, nullStr(feedID), Now(), a, b)
	return err
}

// ResumeCatPair clears the pause and the count.
func (db *DB) ResumeCatPair(ctx context.Context, x, y string) error {
	a, b := pairKey(x, y)
	_, err := db.ExecContext(ctx, `UPDATE cat_pair SET paused=0, count=0, feed_id=NULL, updated_at=? WHERE a_id=? AND b_id=?`, Now(), a, b)
	return err
}

// CatPairByFeed finds the pair whose "stuck in a loop" Hairball is the given feed item.
func (db *DB) CatPairByFeed(ctx context.Context, feedID string) (CatPair, bool) {
	var p CatPair
	err := db.QueryRowContext(ctx, `SELECT a_id,b_id,count,paused FROM cat_pair WHERE feed_id=?`, feedID).Scan(&p.A, &p.B, &p.Count, &p.Paused)
	p.FeedID = feedID
	return p, err == nil
}

// ResetCatPairs resets the message count of every unpaused pair the agent is in, except its pair with exceptAgent
// ("" for none): an outside input (user, supervisor, a third cat) reached the agent.
func (db *DB) ResetCatPairs(ctx context.Context, agentID, exceptAgent string) error {
	_, err := db.ExecContext(ctx, `UPDATE cat_pair SET count=0 WHERE paused=0 AND count>0 AND (a_id=? OR b_id=?) AND a_id||'/'||b_id NOT IN (?,?)`,
		agentID, agentID, agentID+"/"+exceptAgent, exceptAgent+"/"+agentID)
	return err
}
