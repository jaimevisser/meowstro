package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Fake is a scripted provider for tests and demos (no LLM needed).
//
// Prompt syntax, one directive per line:
//
//	say <text>                     -> assistant text
//	tool <name> <json args>        -> calls the agent's MCP tool and reports the result
//	bash <command>                 -> runs like the built-in shell tool (use `+"`bash <cmd>`"+`; output is the echoed command)
//	compacted <n>                  -> report the context size after a compaction (Claude's compact_boundary)
//	sleep <ms>                     -> wait
//	await <path>                   -> wait until the file exists (tests release a turn at an exact point)
//	usage <in> <out> <cr> <cw>     -> report one model call's token usage
//	credits <cumulative nano AIU> [partial] -> report Copilot-style cumulative credits (partial = status not complete)
//
// Any other prompt is echoed ("You said: ...").
//
// An account is "at its usage limit" while the file $XDG_CONFIG_HOME/fake-limit exists in its home: every turn then
// fails at once with the file's content as the error (the way Claude reports "You've hit your 5-hour limit").
type Fake struct{}

// FakeLimitFile is the file (under an account's XDG_CONFIG_HOME) that puts a Fake account at its usage limit.
const FakeLimitFile = "fake-limit"

// SupportsImages: the fake records attachments so tests can assert delivery.
func (Fake) SupportsImages() bool { return true }

var chainRe = regexp.MustCompile(`^Message from (.+?): hop (\d+)/(\d+)$`)

func (Fake) Run(ctx context.Context, spec Spec, emit func(Event)) error {
	sid := spec.ProviderSessionID
	if sid == "" {
		sid = "fake-" + fmt.Sprint(time.Now().UnixNano())
	}
	emit(Event{Kind: EvSession, SessionID: sid})
	for _, kv := range spec.Env {
		if dir, ok := strings.CutPrefix(kv, "XDG_CONFIG_HOME="); ok {
			if b, err := os.ReadFile(filepath.Join(dir, FakeLimitFile)); err == nil {
				emit(Event{Kind: EvDone, Text: strings.TrimSpace(string(b)), IsError: true})
				return nil
			}
		}
	}
	handled := false
	usageCalls := 0
	if len(spec.Images) > 0 {
		var ids []string
		for _, im := range spec.Images {
			ids = append(ids, fmt.Sprintf("%s(%s,%dB)", im.ID, im.Mime, len(im.Data)))
		}
		emit(Event{Kind: EvText, Text: fmt.Sprintf("images received: %s", strings.Join(ids, " "))})
	}
	for _, line := range strings.Split(spec.Prompt, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "say "):
			handled = true
			emit(Event{Kind: EvText, Text: strings.TrimPrefix(line, "say ")})
		case strings.HasPrefix(line, "usage "):
			handled = true
			var t Tokens
			var window int64
			fmt.Sscan(strings.TrimPrefix(line, "usage "), &t.Input, &t.Output, &t.CacheRead, &t.CacheWrite, &window) // "usage in out cr cw [window]"
			usageCalls++
			emit(Event{Kind: EvTokens, MsgID: fmt.Sprint("fake-call-", usageCalls), Model: "fake-model", Window: window, Tokens: &t})
		case strings.HasPrefix(line, "credits "):
			handled = true
			var n int64
			var partial string
			var ctxIn int64
			fmt.Sscan(strings.TrimPrefix(line, "credits "), &n, &partial, &ctxIn) // "credits <nano> [partial|ok] [<last call input>]"
			emit(Event{Kind: EvCredits, NanoAiu: n, CreditsOK: partial != "partial", CallInput: ctxIn})
		case strings.HasPrefix(line, "compacted "):
			handled = true
			var n int64
			fmt.Sscan(strings.TrimPrefix(line, "compacted "), &n)
			emit(Event{Kind: EvCompacted, ContextTokens: n})
		case strings.HasPrefix(line, "sleep "):
			handled = true
			var ms int
			fmt.Sscan(strings.TrimPrefix(line, "sleep "), &ms)
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		case strings.HasPrefix(line, "await "):
			handled = true
			path := strings.TrimSpace(strings.TrimPrefix(line, "await "))
			for {
				if _, err := os.Stat(path); err == nil {
					break
				}
				select {
				case <-time.After(10 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		case strings.HasPrefix(line, "bash "):
			handled = true
			cmd := strings.TrimPrefix(line, "bash ")
			in, _ := json.Marshal(map[string]string{"command": cmd})
			id := fmt.Sprint("toolu_", time.Now().UnixNano())
			emit(Event{Kind: EvToolUse, Name: "Bash", ToolID: id, Input: in})
			emit(Event{Kind: EvToolResult, ToolID: id, Text: "ran: " + cmd})
		case strings.HasPrefix(line, "Message from ") && chainRe.MatchString(line):
			// ping-pong: "Message from X: hop n/m" answers X with "hop n+1/m" until n reaches m (a stateless
			// relay, so a long chain's messages stay as small as the first one)
			handled = true
			g := chainRe.FindStringSubmatch(line)
			var n, total int
			fmt.Sscan(g[2], &n)
			fmt.Sscan(g[3], &total)
			if n < total {
				args, _ := json.Marshal(map[string]string{"to": g[1], "text": fmt.Sprintf("hop %d/%d", n+1, total)})
				emit(Event{Kind: EvToolUse, Name: "mcp__meowstro__send_message", Input: args})
				res, err := callMCP(ctx, spec.MCPURL, "send_message", args)
				if err != nil {
					res = "error: " + err.Error()
				}
				emit(Event{Kind: EvToolResult, Text: res})
			}
		case strings.HasPrefix(line, "tool "):
			handled = true
			rest := strings.TrimPrefix(line, "tool ")
			name, args, _ := strings.Cut(rest, " ")
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			emit(Event{Kind: EvToolUse, Name: "mcp__meowstro__" + name, Input: json.RawMessage(args)})
			res, err := callMCP(ctx, spec.MCPURL, name, json.RawMessage(args))
			if err != nil {
				res = "error: " + err.Error()
			}
			emit(Event{Kind: EvToolResult, Text: res})
		}
	}
	if !handled {
		emit(Event{Kind: EvText, Text: "You said: " + strings.TrimSpace(spec.Prompt)})
	}
	emit(Event{Kind: EvDone})
	return nil
}

func callMCP(ctx context.Context, url, name string, args json.RawMessage) (string, error) {
	if url == "" {
		return "", fmt.Errorf("no MCP endpoint")
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var r struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", err
	}
	if r.Error != nil {
		return "", fmt.Errorf("%s", r.Error.Message)
	}
	var sb strings.Builder
	for _, c := range r.Result.Content {
		sb.WriteString(c.Text)
	}
	return sb.String(), nil
}
