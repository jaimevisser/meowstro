package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Agy runs Google's Antigravity CLI headless: `agy -p "<prompt>" --output-format stream-json`, one process per turn.
// Sessions are agy "conversations": the conversation_id from the stream is the provider session id and later turns
// pass it back with --conversation. The Meowstro MCP server is attached through the workspace file
// <cwd>/.agents/mcp_config.json (written before the turn, excluded from git).
//
// Verified on agy 1.5.31 (see docs/providers.md, Google Antigravity): the flags, the signed-out error envelope and the
// MCP config loading. The stream parser still accepts payload fields at the top level of an event or nested under a
// key named like the event ("step_update": {...}) or "data"/"payload", since not every event shape has been seen.
type Agy struct{}

// agyPermissionFlag lets headless kittens use their tools. `--mode auto` is not enough: in print mode agy
// soft-denies MCP tool calls ("Print mode: soft-denying tool confirmation \"McpTool\"") and cancels the turn, so the
// Meowstro MCP tools never run. Kittens already work inside their own worktree, the same trust as the other
// providers' skip-permissions modes.
var agyPermissionFlag = []string{"--dangerously-skip-permissions"}

// Args builds the arguments for a turn (exported for tests).
func (Agy) Args(spec Spec) []string {
	args := []string{"-p", spec.Prompt, "--output-format", "stream-json"}
	if spec.ProviderSessionID != "" {
		args = append(args, "--conversation", spec.ProviderSessionID)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	return append(args, agyPermissionFlag...)
}

// agyMCPConfig writes the workspace MCP config for the per-agent Meowstro server and keeps it out of git.
// The server entry carries the URL under every key name the Gemini/Antigravity config formats are known to use.
func agyMCPConfig(cwd, url string) (cleanup func()) {
	if cwd == "" || url == "" {
		return func() {}
	}
	dir := filepath.Join(cwd, ".agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return func() {}
	}
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"meowstro": map[string]any{"type": "http", "url": url, "httpUrl": url, "serverUrl": url}}})
	path := filepath.Join(dir, "mcp_config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		return func() {}
	}
	if out, err := exec.Command("git", "-C", cwd, "rev-parse", "--git-path", "info/exclude").Output(); err == nil {
		ex := strings.TrimSpace(string(out))
		if !filepath.IsAbs(ex) {
			ex = filepath.Join(cwd, ex)
		}
		if b, _ := os.ReadFile(ex); !bytes.Contains(b, []byte("/.agents/")) {
			os.MkdirAll(filepath.Dir(ex), 0o755)
			if f, err := os.OpenFile(ex, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				f.WriteString("\n/.agents/\n")
				f.Close()
			}
		}
	}
	return func() { os.Remove(path); os.Remove(dir) } // the dir only goes if it is empty
}

func (a Agy) Run(ctx context.Context, spec Spec, emit func(Event)) error {
	name := spec.Command
	if name == "" {
		name = "agy"
	}
	if spec.ProviderSessionID == "" && spec.SystemPrompt != "" {
		// no system prompt flag: the context goes in front of the first message of a conversation
		spec.Prompt = spec.SystemPrompt + "\n\n---\n\n" + spec.Prompt
	}
	defer agyMCPConfig(spec.Cwd, spec.MCPURL)()
	return a.runOnce(ctx, name, spec, emit)
}

func (a Agy) runOnce(ctx context.Context, name string, spec Spec, emit func(Event)) error {
	cmd := exec.CommandContext(ctx, name, a.Args(spec)...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
	configureProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("agy: %v", err)
	}
	p := &agyParser{emit: emit, text: map[int]*strings.Builder{}, tools: map[int]bool{}}
	rd := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, rerr := rd.ReadBytes('\n')
		if l := bytes.TrimSpace(line); len(l) > 0 {
			p.line(l)
		}
		if rerr != nil {
			if rerr != io.EOF {
				p.raw.WriteString(rerr.Error())
			}
			break
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.done {
		return nil
	}
	// exit 0 but no result event: the streamed text is the answer
	if werr == nil && p.emittedText {
		emit(Event{Kind: EvDone})
		return nil
	}
	// No result and no usable text: say so, with the last stderr line (or stdout) as the hint, so the cat fails
	// instead of ending idle.
	msg := "agy ended without a result"
	if werr != nil {
		msg += " (" + werr.Error() + ")"
	}
	hint := agyTail(strings.TrimSpace(errb.String()))
	if hint == "" {
		hint = agyTail(strings.TrimSpace(p.raw.String()))
	}
	if hint != "" {
		msg += ": " + hint
	}
	return errors.New("agy: " + agyFriendly(msg))
}

// agyTail keeps the end of a CLI output, where the reason usually is, capped for an error message.
func agyTail(s string) string {
	const max = 300
	if len(s) > max {
		return "..." + s[len(s)-max:]
	}
	return s
}

// agyFriendly turns the CLI's authentication error into a sentence that says what to do.
func agyFriendly(msg string) string {
	l := strings.ToLower(msg)
	if strings.Contains(l, "authentication required") || strings.Contains(l, "authentication failed") || strings.Contains(l, "not signed in") || strings.Contains(l, "please sign in") {
		return "authentication required: sign in again (Settings > Accounts)"
	}
	return msg
}

// agyParser turns stream-json lines into provider events.
type agyParser struct {
	emit        func(Event)
	session     string
	text        map[int]*strings.Builder // text_delta per step
	tools       map[int]bool             // tool steps already announced
	emittedText bool
	done        bool
	raw         strings.Builder // non-JSON output, for error messages
}

// field looks a key up at the top level of the event, then under a key named like the event, "data" or "payload".
func agyField(m map[string]any, kind, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for _, k := range []string{kind, "data", "payload"} {
		if sub, ok := m[k].(map[string]any); ok && k != "" {
			if v, ok := sub[key]; ok {
				return v, true
			}
		}
	}
	return nil, false
}

func agyStr(m map[string]any, kind, key string) string {
	v, _ := agyField(m, kind, key)
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprint(t)
	}
	return ""
}

func agyInt(m map[string]any, kind, key string) int {
	v, _ := agyField(m, kind, key)
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func (p *agyParser) line(b []byte) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		p.raw.Write(b)
		p.raw.WriteByte('\n')
		return
	}
	kind, _ := m["event"].(string)
	if kind == "" {
		kind, _ = m["type"].(string)
	}
	if cid := agyStr(m, kind, "conversation_id"); cid != "" && cid != p.session {
		p.session = cid
		p.emit(Event{Kind: EvSession, SessionID: cid})
	}
	switch kind {
	case "step_update":
		p.step(m, kind)
	case "result":
		p.result(m, kind)
	}
}

func (p *agyParser) step(m map[string]any, kind string) {
	idx := agyInt(m, kind, "step_index")
	state := strings.ToUpper(agyStr(m, kind, "state"))
	switch strings.ToLower(agyStr(m, kind, "step_type")) {
	case "agent_response":
		if d := agyStr(m, kind, "text_delta"); d != "" {
			b := p.text[idx]
			if b == nil {
				b = &strings.Builder{}
				p.text[idx] = b
			}
			b.WriteString(d)
			p.emit(Event{Kind: EvTextDelta, Text: d})
		}
		if state == "DONE" {
			text := ""
			if b := p.text[idx]; b != nil {
				text = b.String()
			} else {
				text = agyStr(m, kind, "text")
			}
			delete(p.text, idx)
			if strings.TrimSpace(text) != "" {
				p.emittedText = true
				p.emit(Event{Kind: EvText, Text: strings.TrimSpace(text)})
			}
		}
	case "tool":
		info, _ := agyField(m, kind, "tool_info")
		ti, _ := info.(map[string]any)
		name := agyStr(m, kind, "tool_name")
		if name == "" && ti != nil {
			name, _ = ti["name"].(string)
		}
		if !p.tools[idx] && name != "" {
			p.tools[idx] = true
			in := json.RawMessage("{}")
			if ti != nil && ti["parameters"] != nil {
				if b, err := json.Marshal(ti["parameters"]); err == nil {
					in = b
				}
			}
			p.emit(Event{Kind: EvToolUse, Name: name, ToolID: fmt.Sprint(idx), Input: in})
		}
		if state == "DONE" && ti != nil {
			out, _ := ti["output"].(string)
			if e, _ := ti["error"].(string); e != "" {
				out = "error: " + e
			}
			if out != "" {
				p.emit(Event{Kind: EvToolResult, ToolID: fmt.Sprint(idx), Text: out})
			}
		}
	}
}

func (p *agyParser) result(m map[string]any, kind string) {
	p.done = true
	status := strings.ToUpper(agyStr(m, kind, "status"))
	response := agyStr(m, kind, "response")
	errText := agyStr(m, kind, "error")
	if !p.emittedText && strings.TrimSpace(response) != "" {
		p.emittedText = true
		p.emit(Event{Kind: EvText, Text: strings.TrimSpace(response)})
	}
	switch status {
	case "", "SUCCESS":
		p.emit(Event{Kind: EvDone, Text: response})
	default:
		msg := errText
		if msg == "" {
			msg = "agy finished with status " + status
		}
		if status == "WAITING" && errText == "" {
			msg = "agy is waiting for an approval it cannot get in headless mode"
		}
		p.emit(Event{Kind: EvDone, Text: agyFriendly(msg), IsError: true})
	}
}
