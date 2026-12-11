package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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
		// Non-interactive runs deny anything needing approval, so tools must be pre-allowed.
		args = append(args, "--allow-all-tools")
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
	return args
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
	cmd := exec.CommandContext(ctx, name, c.Args(spec)...)
	cmd.Dir = spec.Cwd
	cmd.Env = spec.Env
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
	emit(Event{Kind: EvDone})
	return nil
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
