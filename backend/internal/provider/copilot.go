package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Copilot runs the GitHub Copilot CLI in programmatic mode (`copilot -p`), one process per turn.
// The reply is the CLI's plain-text output; the Meowstro MCP server is attached with --additional-mcp-config.
// Sessions: each agent conversation is one Copilot session (--session-id), resumed on every later turn.
type Copilot struct{}

func (Copilot) Args(spec Spec) []string {
	args := []string{"-p", spec.Prompt, "-s", "--no-ask-user"}
	if spec.ProviderSessionID != "" {
		// the CLI resumes the session if it exists and creates it with this id otherwise, so the history
		// stays on Copilot's side and each turn only sends the new message
		args = append(args, "--session-id", spec.ProviderSessionID)
	}
	if spec.PermissionMode == "bypass" || spec.PermissionMode == "accept_edits" || spec.PermissionMode == "" || spec.PermissionMode == "ask" {
		// Non-interactive runs deny anything needing approval, so tools must be pre-allowed. Paths too: without
		// --allow-all-paths a command that touches files outside the worktree (python reading its stdlib or a
		// venv, test runners, compilers) is refused with "no interactive user response was available".
		// Agents still run inside their own worktree and account home (see AGENTS.md isolation rules).
		args = append(args, "--allow-all-tools", "--allow-all-paths")
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.MCPURL != "" {
		// the per-agent Meowstro MCP server: this is how Copilot agents get their toys
		cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"meowstro": map[string]any{"type": "http", "url": spec.MCPURL, "tools": []string{"*"}}}})
		args = append(args, "--additional-mcp-config", string(cfg))
	}
	if len(spec.ExcludeTools) > 0 {
		args = append(args, "--excluded-tools")
		args = append(args, spec.ExcludeTools...)
	}
	if spec.Effort != "" {
		args = append(args, "--reasoning-effort", spec.Effort)
	}
	if spec.usageFile != "" {
		args = append(args, "--usage-output-file", spec.usageFile)
	}
	for _, f := range spec.imageFiles {
		args = append(args, "--attachment", f)
	}
	return args
}

// SupportsImages: the CLI takes image files with --attachment.
func (Copilot) SupportsImages() bool { return true }

var imageExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// writeImages stores the turn's images as temp files for --attachment; the returned func deletes them.
func writeImages(images []Image) (paths []string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "meowstro-img-")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup = func() { os.RemoveAll(dir) }
	for i, im := range images {
		p := filepath.Join(dir, fmt.Sprintf("image-%d%s", i+1, imageExt[im.Mime]))
		if err := os.WriteFile(p, im.Data, 0o600); err != nil {
			cleanup()
			return nil, func() {}, err
		}
		paths = append(paths, p)
	}
	return paths, cleanup, nil
}

func (c Copilot) Run(ctx context.Context, spec Spec, emit func(Event)) error {
	name := spec.Command
	if name == "" {
		name = "copilot"
	}
	// First turn of a conversation: create the session id and send the system context once.
	// Later turns resume the session, so only the new message goes in (long contexts are expensive).
	newSession := spec.ProviderSessionID == ""
	if newSession {
		spec.ProviderSessionID = newUUID()
		if spec.SystemPrompt != "" {
			spec.Prompt = spec.SystemPrompt + "\n\n---\n\n" + spec.Prompt
		}
	}
	if len(spec.Images) > 0 {
		paths, cleanup, err := writeImages(spec.Images)
		if err != nil {
			return err
		}
		defer cleanup()
		spec.imageFiles = paths
	}
	if d, err := os.MkdirTemp("", "meowstro-usage-"); err == nil {
		defer os.RemoveAll(d)
		spec.usageFile = filepath.Join(d, "usage.json")
	}
	cmd := exec.CommandContext(ctx, name, c.Args(spec)...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
	configureProcess(cmd)
	cmd.WaitDelay = 5 * time.Second // a stray child holding stdout must not block the turn after the CLI exited
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(fmt.Sprintf("copilot: %s", msg))
	}
	if newSession {
		emit(Event{Kind: EvSession, SessionID: spec.ProviderSessionID}) // only now that the session really exists
	}
	if t := strings.TrimSpace(out.String()); t != "" {
		emit(Event{Kind: EvText, Text: t})
	}
	// The session log has one usage record per model call: real per-call tokens and the model's prompt limit.
	if f, err := os.Open(CopilotSessionLog(spec.Env, spec.ProviderSessionID)); err == nil {
		for i, call := range ParseCopilotEvents(f) {
			id := call.ID
			if id == "" {
				id = fmt.Sprint("copilot-call-", i)
			}
			emit(Event{Kind: EvTokens, MsgID: id, Model: call.Model, Window: call.Window,
				Tokens: &Tokens{Input: call.Input, Output: call.Output, CacheRead: call.CacheRead, CacheWrite: call.CacheWr}})
		}
		f.Close()
	}
	if spec.usageFile != "" {
		if b, err := os.ReadFile(spec.usageFile); err == nil {
			if nano, ok, found := ParseCopilotUsage(b); found {
				emit(Event{Kind: EvCredits, NanoAiu: nano, CreditsOK: ok, CallInput: ParseCopilotContext(b)})
			}
		}
	}
	emit(Event{Kind: EvDone})
	return nil
}

// ParseCopilotUsage reads the file written by `copilot --usage-output-file`. totalNanoAiu is cumulative for the
// Copilot session (a resumed run adds to the earlier runs'), in nano AI credits (credits = nano/1e9). ok is false when
// aiCreditsStatus is not "complete" (the figure may be partial); found is false when the file has no credits at all.
func ParseCopilotUsage(b []byte) (nano int64, ok, found bool) {
	var u struct {
		TotalNanoAiu   *float64 `json:"totalNanoAiu"`
		AICreditStatus string   `json:"aiCreditsStatus"`
	}
	if json.Unmarshal(b, &u) != nil || u.TotalNanoAiu == nil {
		return 0, false, false
	}
	return int64(*u.TotalNanoAiu), u.AICreditStatus == "complete", true
}

// ParseCopilotContext returns lastCallInputTokens of the usage file: the total input of the last model call, cache
// reads included (verified: it equals tokenDetails input + cache_read), i.e. how full the context is. 0 = not reported.
func ParseCopilotContext(b []byte) int64 {
	var u struct {
		Last *float64 `json:"lastCallInputTokens"`
	}
	if json.Unmarshal(b, &u) != nil || u.Last == nil || *u.Last < 0 {
		return 0
	}
	return int64(*u.Last)
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
