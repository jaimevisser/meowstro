package store

import (
	"context"
	"encoding/json"
	"time"
)

// McpServer is a user-defined MCP server a cat can be given next to the built-in meowstro one.
type McpServer struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"` // stdio | http
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
	Description string            `json:"description"`
	UpdatedAt   int64             `json:"updated_at"`
}

func (db *DB) ListMcpServers(ctx context.Context) ([]McpServer, error) {
	rows, err := db.QueryContext(ctx, `SELECT name,type,command,args,env,url,headers,description,updated_at FROM mcp_server ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []McpServer{}
	for rows.Next() {
		var s McpServer
		var args, env, headers string
		if err := rows.Scan(&s.Name, &s.Type, &s.Command, &args, &env, &s.URL, &headers, &s.Description, &s.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(args), &s.Args)
		_ = json.Unmarshal([]byte(env), &s.Env)
		_ = json.Unmarshal([]byte(headers), &s.Headers)
		if s.Args == nil {
			s.Args = []string{}
		}
		if s.Env == nil {
			s.Env = map[string]string{}
		}
		if s.Headers == nil {
			s.Headers = map[string]string{}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (db *DB) GetMcpServer(ctx context.Context, name string) (McpServer, error) {
	all, err := db.ListMcpServers(ctx)
	if err != nil {
		return McpServer{}, err
	}
	for _, s := range all {
		if s.Name == name {
			return s, nil
		}
	}
	return McpServer{}, ErrNotFound
}

func (db *DB) PutMcpServer(ctx context.Context, s McpServer) error {
	args, _ := json.Marshal(s.Args)
	env, _ := json.Marshal(s.Env)
	headers, _ := json.Marshal(s.Headers)
	now := time.Now().UnixMilli()
	_, err := db.ExecContext(ctx, `INSERT INTO mcp_server(name,type,command,args,env,url,headers,description,updated_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET type=excluded.type, command=excluded.command, args=excluded.args, env=excluded.env, url=excluded.url,
		headers=excluded.headers, description=excluded.description, updated_at=excluded.updated_at`,
		s.Name, s.Type, s.Command, string(args), string(env), s.URL, string(headers), s.Description, now)
	if err != nil {
		return err
	}
	if err := db.SetSecretVersion(ctx, "mcp_server", s.Name, "env", now); err != nil {
		return err
	}
	return db.SetSecretVersion(ctx, "mcp_server", s.Name, "headers", now)
}

func (db *DB) DeleteMcpServer(ctx context.Context, name string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM mcp_server WHERE name=?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return db.DeleteSecretVersion(ctx, "mcp_server", name)
}
