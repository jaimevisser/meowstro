package store

import "context"

// CatRef identifies a cat in a message; resolved at read time, so it also works for ended/archived cats.
type CatRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AvatarSeed string `json:"avatar_seed"`
	Kind       string `json:"kind"`
}

// CatMessage is one cat-to-cat message.
type CatMessage struct {
	ID            string `json:"id"`
	From          CatRef `json:"from"`
	To            CatRef `json:"to"`
	Kind          string `json:"kind"`
	Text          string `json:"text"`
	ReplyTo       string `json:"reply_to"`
	ChatMessageID string `json:"chat_message_id"`
	CreatedAt     int64  `json:"created_at"`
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
	return m, err
}

// AddCatMessage stores a cat message (m.ID and m.CreatedAt are set) and returns it with names resolved.
func (db *DB) AddCatMessage(ctx context.Context, m CatMessage) (CatMessage, error) {
	m.ID, m.CreatedAt = NewID(), Now()
	_, err := db.ExecContext(ctx, `INSERT INTO cat_message(id,from_agent_id,to_agent_id,kind,text,reply_to,chat_message_id,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		m.ID, m.From.ID, m.To.ID, m.Kind, m.Text, nullStr(m.ReplyTo), nullStr(m.ChatMessageID), m.CreatedAt)
	if err != nil {
		return CatMessage{}, err
	}
	return db.GetCatMessage(ctx, m.ID)
}

func (db *DB) GetCatMessage(ctx context.Context, id string) (CatMessage, error) {
	m, err := scanCatMessage(db.QueryRowContext(ctx, catMessageSelect+` WHERE c.id=?`, id))
	return m, notFound(err)
}

// ListCatMessages returns the messages to and from an agent, newest first. with, kind and before (a cat message id) are optional filters.
func (db *DB) ListCatMessages(ctx context.Context, agentID, with, kind, before string, limit int) ([]CatMessage, error) {
	q := catMessageSelect + ` WHERE (c.from_agent_id=? OR c.to_agent_id=?)`
	args := []any{agentID, agentID}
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
	return out, rows.Err()
}
