package store

import (
	"context"
	"encoding/json"
)

// Boop is an automation that activates a cat (agent) with a prompt.
type Boop struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	AgentID     string          `json:"agent_id"`
	AgentName   string          `json:"agent_name"`
	AvatarSeed  string          `json:"avatar_seed"`
	Source      string          `json:"source"`
	Config      json.RawMessage `json:"config"`
	Prompt      string          `json:"prompt"`
	Enabled     bool            `json:"enabled"`
	NextFireAt  int64           `json:"next_fire_at"`
	LastFiredAt int64           `json:"last_fired_at"`
	FireCount   int             `json:"fire_count"`
	LastError   string          `json:"last_error"`
	CreatedAt   int64           `json:"created_at"`
}

const boopSelect = `SELECT b.id,b.name,b.agent_id,COALESCE(a.name,''),COALESCE(NULLIF(a.avatar_seed,''),a.id,''),b.source,b.config,b.prompt,b.enabled,b.next_fire_at,b.last_fired_at,b.fire_count,b.last_error,b.created_at
	FROM boop b LEFT JOIN agent a ON a.id=b.agent_id`

func scanBoop(r interface{ Scan(...any) error }) (Boop, error) {
	var b Boop
	var cfg string
	var en int
	err := r.Scan(&b.ID, &b.Name, &b.AgentID, &b.AgentName, &b.AvatarSeed, &b.Source, &cfg, &b.Prompt, &en, &b.NextFireAt, &b.LastFiredAt, &b.FireCount, &b.LastError, &b.CreatedAt)
	b.Config = json.RawMessage(cfg)
	b.Enabled = en != 0
	return b, err
}

func (db *DB) CreateBoop(ctx context.Context, b Boop) (Boop, error) {
	b.ID, b.CreatedAt = NewID(), Now()
	_, err := db.ExecContext(ctx, `INSERT INTO boop(id,name,agent_id,source,config,prompt,enabled,next_fire_at,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		b.ID, b.Name, b.AgentID, b.Source, string(rawOr(b.Config, "{}")), b.Prompt, b.Enabled, b.NextFireAt, b.CreatedAt)
	if err != nil {
		return b, err
	}
	return db.GetBoop(ctx, b.ID)
}

func (db *DB) GetBoop(ctx context.Context, id string) (Boop, error) {
	b, err := scanBoop(db.QueryRowContext(ctx, boopSelect+` WHERE b.id=?`, id))
	return b, notFound(err)
}

func (db *DB) ListBoops(ctx context.Context) ([]Boop, error) {
	rows, err := db.QueryContext(ctx, boopSelect+` ORDER BY b.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Boop{}
	for rows.Next() {
		b, err := scanBoop(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DueBoops returns enabled boops whose next fire time has passed.
func (db *DB) DueBoops(ctx context.Context, now int64) ([]Boop, error) {
	rows, err := db.QueryContext(ctx, boopSelect+` WHERE b.enabled=1 AND b.next_fire_at>0 AND b.next_fire_at<=? ORDER BY b.next_fire_at`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Boop
	for rows.Next() {
		b, err := scanBoop(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SaveBoop overwrites the editable fields and the schedule state of a boop.
func (db *DB) SaveBoop(ctx context.Context, b Boop) error {
	_, err := db.ExecContext(ctx, `UPDATE boop SET name=?,agent_id=?,config=?,prompt=?,enabled=?,next_fire_at=?,last_fired_at=?,fire_count=?,last_error=? WHERE id=?`,
		b.Name, b.AgentID, string(rawOr(b.Config, "{}")), b.Prompt, b.Enabled, b.NextFireAt, b.LastFiredAt, b.FireCount, b.LastError, b.ID)
	return err
}

func (db *DB) DeleteBoop(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM boop WHERE id=?`, id)
	return err
}
