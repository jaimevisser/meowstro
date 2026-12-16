package store

import "context"

// ToolStat is one tool's use in a time window. Names are normalised: the MCP prefix
// `mcp__meowstro__` is stripped, so Meowstro tools count once however the provider names them.
type ToolStat struct {
	Name             string `json:"name"`
	Calls            int    `json:"calls"`
	Cats             int    `json:"cats"`
	AvgResultChars   int    `json:"avg_result_chars"`
	MaxResultChars   int    `json:"max_result_chars"`
	TotalInputBytes  int64  `json:"total_input_bytes"`
	AvgInputBytes    int64  `json:"avg_input_bytes"`
	MaxInputBytes    int64  `json:"max_input_bytes"`
	TotalResultBytes int64  `json:"total_result_bytes"`
	AvgResultBytes   int64  `json:"avg_result_bytes"`
	MaxResultBytes   int64  `json:"max_result_bytes"`
	LastUsed         int64  `json:"last_used"`
}

// ToolStatsFilter narrows ToolStats: AgentID limits to one cat, Kind ("agent" or "purrvisor") to one kind; empty = all.
type ToolStatsFilter struct {
	AgentID string
	Kind    string
}

// ToolStats aggregates tool_call messages created at or after since (unix ms). Each call is paired with
// the first tool_result after it in the same session (the stored blocks carry no tool id); calls without
// one count as 0 chars. Rides on the message(role, created_at) index.
func (db *DB) ToolStats(ctx context.Context, since int64, f ToolStatsFilter) ([]ToolStat, error) {
	where := ""
	args := []any{since}
	if f.AgentID != "" {
		where += " AND s.agent_id = ?"
		args = append(args, f.AgentID)
	}
	if f.Kind != "" {
		where += " AND a.kind = ?"
		args = append(args, f.Kind)
	}
	rows, err := db.QueryContext(ctx, `
		WITH calls AS (
			SELECT m.session_id, m.seq, m.created_at, s.agent_id,
			       json_extract(m.content,'$[0].input') AS input,
			       CASE WHEN substr(json_extract(m.content,'$[0].name'),1,15) = 'mcp__meowstro__'
			            THEN substr(json_extract(m.content,'$[0].name'),16)
			            ELSE json_extract(m.content,'$[0].name') END AS name
			FROM message m JOIN session s ON s.id = m.session_id JOIN agent a ON a.id = s.agent_id
			WHERE m.role = 'tool_call' AND m.created_at >= ?`+where+`
		), paired AS (
			SELECT c.*, (SELECT json_extract(r.content,'$[0].text') FROM message r
			             WHERE r.session_id = c.session_id AND r.seq > c.seq AND r.role = 'tool_result'
			             ORDER BY r.seq LIMIT 1) AS rtext
			FROM calls c
			WHERE c.name IS NOT NULL AND c.name <> ''
		), sized AS (
			SELECT p.*, length(rtext) AS rlen, length(CAST(rtext AS BLOB)) AS rbytes,
			       length(CAST(input AS BLOB)) AS ibytes
			FROM paired p
		)
		SELECT name, COUNT(*), COUNT(DISTINCT agent_id),
		       COALESCE(CAST(ROUND(AVG(COALESCE(rlen,0))) AS INTEGER), 0),
		       COALESCE(MAX(rlen), 0), MAX(created_at),
		       COALESCE(SUM(ibytes), 0), COALESCE(CAST(ROUND(AVG(COALESCE(ibytes,0))) AS INTEGER), 0), COALESCE(MAX(ibytes), 0),
		       COALESCE(SUM(rbytes), 0), COALESCE(CAST(ROUND(AVG(COALESCE(rbytes,0))) AS INTEGER), 0), COALESCE(MAX(rbytes), 0)
		FROM sized GROUP BY name ORDER BY COUNT(*) DESC, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ToolStat{}
	for rows.Next() {
		var t ToolStat
		if err := rows.Scan(&t.Name, &t.Calls, &t.Cats, &t.AvgResultChars, &t.MaxResultChars, &t.LastUsed,
			&t.TotalInputBytes, &t.AvgInputBytes, &t.MaxInputBytes, &t.TotalResultBytes, &t.AvgResultBytes, &t.MaxResultBytes); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
