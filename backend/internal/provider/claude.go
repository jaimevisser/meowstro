package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// claudeExitGrace is how long a CLI that printed its result may take to exit before it is killed.
var claudeExitGrace = 5 * time.Second

// Claude runs `claude -p` with stream-json output, one process per turn (sessions resume via --resume).
type Claude struct{}

// Args builds the CLI arguments for a turn (exported for tests).
func (Claude) Args(spec Spec) []string {
	args := []string{"-p", spec.Prompt, "--output-format", "stream-json", "--verbose"}
	if len(spec.Images) > 0 {
		// a turn with images sends the user message (text + image blocks) as stream-json on stdin instead of the -p text
		args = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	}
	if spec.ProviderSessionID != "" {
		args = append(args, "--resume", spec.ProviderSessionID)
	}
	if spec.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", spec.SystemPrompt)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	for _, d := range spec.AddDirs {
		args = append(args, "--add-dir", d)
	}
	if spec.MCPURL != "" {
		cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"meowstro": map[string]any{"type": "http", "url": spec.MCPURL}}})
		args = append(args, "--mcp-config", string(cfg))
	}
	if len(spec.ExcludeTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(spec.ExcludeTools, ","))
	}
	switch spec.PermissionMode {
	default: // bypass (the default): agents are not micro-managed
		args = append(args, "--dangerously-skip-permissions")
	case "accept_edits":
		args = append(args, "--permission-mode", "acceptEdits")
	case "ask": // opt-in only: edits auto-accepted, everything else goes through the feed
		args = append(args, "--permission-mode", "acceptEdits")
		if spec.MCPURL != "" {
			args = append(args, "--permission-prompt-tool", "mcp__meowstro__approve")
		}
	}
	return args
}

// SupportsImages: Claude takes image content blocks.
func (Claude) SupportsImages() bool { return true }

// StdinMessage is the stream-json user message for a turn with images: the prompt text and one base64 image block per image.
func (Claude) StdinMessage(spec Spec) []byte {
	var content []map[string]any
	if strings.TrimSpace(spec.Prompt) != "" {
		content = append(content, map[string]any{"type": "text", "text": spec.Prompt})
	}
	for _, im := range spec.Images {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": im.Mime, "data": base64.StdEncoding.EncodeToString(im.Data)}})
	}
	b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}})
	return append(b, '\n')
}

func (c Claude) Run(ctx context.Context, spec Spec, emit func(Event)) error {
	cmdName := spec.Command
	if cmdName == "" {
		cmdName = "claude"
	}
	cmd := exec.CommandContext(ctx, cmdName, c.Args(spec)...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
	if len(spec.Images) > 0 {
		cmd.Stdin = bytes.NewReader(c.StdinMessage(spec))
	}
	configureProcess(cmd)
	cmd.WaitDelay = 2 * time.Second // a stray child holding stderr/stdout must not block Wait after the CLI exited
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", cmdName, err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	doneSent := false
	scanDone := make(chan struct{})
	resultSeen := make(chan struct{})
	go func() {
		defer close(scanDone)
		for sc.Scan() {
			for _, ev := range ParseClaudeLine(sc.Bytes()) {
				emit(ev)
				if ev.Kind == EvDone && !doneSent {
					doneSent = true
					close(resultSeen)
				}
			}
		}
	}()
	// The turn is over when the CLI printed its result. A CLI that then does not exit (a tool it started keeps
	// it or its stdout open) must not leave the agent "working" forever: after a grace period it is killed.
	waitExit := func() {
		select {
		case <-scanDone:
		case <-time.After(claudeExitGrace):
			cmd.Process.Kill()
		case <-ctx.Done():
			cmd.Process.Kill()
		}
	}
	select {
	case <-scanDone:
	case <-resultSeen:
		waitExit()
	case <-ctx.Done():
		cmd.Process.Kill()
	}
	werr := cmd.Wait() // also closes the pipe, which ends the scanner if a stray child still holds it
	<-scanDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if werr != nil && !doneSent {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = werr.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// ParseClaudeLine converts one stream-json line into events.
func ParseClaudeLine(line []byte) []Event {
	var m struct {
		Type      string       `json:"type"`
		Subtype   string       `json:"subtype"`
		SessionID string       `json:"session_id"`
		Result    string       `json:"result"`
		IsError   bool         `json:"is_error"`
		Cost      float64      `json:"total_cost_usd"`
		Usage     *claudeUsage `json:"usage"`
		// compact_boundary: the stream spells it compact_metadata (snake) and the session log compactMetadata (camel).
		CompactSnake *claudeCompact `json:"compact_metadata"`
		CompactCamel *claudeCompact `json:"compactMetadata"`
		Message      struct {
			ID      string          `json:"id"`
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
			Usage   *claudeUsage    `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil {
		return nil
	}
	var out []Event
	switch m.Type {
	case "system":
		if m.SessionID != "" {
			out = append(out, Event{Kind: EvSession, SessionID: m.SessionID})
		}
		if m.Subtype == "compact_boundary" {
			c := m.CompactSnake
			if c == nil {
				c = m.CompactCamel
			}
			if c != nil && c.post() > 0 {
				out = append(out, Event{Kind: EvCompacted, ContextTokens: c.post()})
			}
		}
	case "assistant":
		var blocks []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(m.Message.Content, &blocks) != nil {
			return nil
		}
		if m.Message.Usage != nil && m.Message.ID != "" {
			out = append(out, Event{Kind: EvTokens, MsgID: m.Message.ID, Model: m.Message.Model, Tokens: m.Message.Usage.tokens()})
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					out = append(out, Event{Kind: EvText, Text: b.Text})
				}
			case "tool_use":
				out = append(out, Event{Kind: EvToolUse, Name: b.Name, ToolID: b.ID, Input: b.Input})
			}
		}
	case "user":
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(m.Message.Content, &blocks) != nil {
			return nil
		}
		for _, b := range blocks {
			if b.Type == "tool_result" {
				out = append(out, Event{Kind: EvToolResult, ToolID: b.ToolUseID, Text: flattenContent(b.Content)})
			}
		}
	case "result":
		if m.SessionID != "" {
			out = append(out, Event{Kind: EvSession, SessionID: m.SessionID})
		}
		if m.Usage != nil {
			out = append(out, Event{Kind: EvTokens, Final: true, Tokens: m.Usage.tokens()})
		}
		if m.Cost > 0 {
			out = append(out, Event{Kind: EvUsage, CostUSD: m.Cost})
		}
		out = append(out, Event{Kind: EvDone, Text: m.Result, IsError: m.IsError || strings.HasPrefix(m.Subtype, "error")})
	}
	return out
}

type claudeCompact struct {
	PostSnake int64 `json:"post_tokens"`
	PostCamel int64 `json:"postTokens"`
}

// post is the context size after the compaction; 0 when the CLI did not report it.
func (c *claudeCompact) post() int64 {
	if c.PostSnake > 0 {
		return c.PostSnake
	}
	return c.PostCamel
}

type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

func (u *claudeUsage) tokens() *Tokens {
	return &Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
}

func flattenContent(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Text)
		}
		return sb.String()
	}
	return string(raw)
}
