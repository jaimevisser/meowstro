package provider

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

// CopilotCall is one model call from a Copilot session log (`session.usage_record`).
type CopilotCall struct {
	ID                                string
	Model                             string
	Input, Output, CacheRead, CacheWr int64 // Input excludes the cache tokens (Copilot's inputTokens includes them)
	Window                            int64 // maxPromptTokens, 0 = unknown
}

// CopilotSessionLog is <COPILOT_HOME>/session-state/<session id>/events.jsonl.
func CopilotSessionLog(env []string, sessionID string) string {
	home := ""
	for _, kv := range env {
		if v, ok := cutPrefix(kv, "COPILOT_HOME="); ok {
			home = v
		}
	}
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(h, ".copilot")
	}
	return filepath.Join(home, "session-state", sessionID, "events.jsonl")
}

func cutPrefix(s, p string) (string, bool) {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):], true
	}
	return "", false
}

// ParseCopilotEvents returns the main agent's model calls of the LAST run in a session log: every `user.message`
// starts a run (a resumed session appends to one file), so only records after the last one count. Calls of sub-agents
// are left out (they have an agentId and are not part of the cat's own context). Lines of other types are skipped
// without being decoded (the log also holds huge message snapshots).
func ParseCopilotEvents(r io.Reader) []CopilotCall {
	var calls []CopilotCall
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		switch {
		case bytes.HasPrefix(line, []byte(`{"type":"user.message"`)):
			calls = nil
		case bytes.HasPrefix(line, []byte(`{"type":"session.usage_record"`)):
			var ev struct {
				AgentID string `json:"agentId"`
				Data    struct {
					Usage struct {
						Model      string  `json:"model"`
						In         int64   `json:"inputTokens"`
						Out        int64   `json:"outputTokens"`
						CacheRead  int64   `json:"cacheReadTokens"`
						CacheWrite int64   `json:"cacheWriteTokens"`
						Window     int64   `json:"maxPromptTokens"`
						APICallID  string  `json:"apiCallId"`
						SubAgent   *string `json:"agentId"`
					} `json:"usage"`
				} `json:"data"`
			}
			if json.Unmarshal(line, &ev) == nil && ev.AgentID == "" && ev.Data.Usage.SubAgent == nil {
				u := ev.Data.Usage
				in := u.In - u.CacheRead - u.CacheWrite
				if in < 0 {
					in = 0
				}
				calls = append(calls, CopilotCall{ID: u.APICallID, Model: u.Model, Input: in, Output: u.Out, CacheRead: u.CacheRead, CacheWr: u.CacheWrite, Window: u.Window})
			}
		}
		if err != nil {
			return calls
		}
	}
}
