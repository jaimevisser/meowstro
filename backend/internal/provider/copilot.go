package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Copilot runs the GitHub Copilot CLI in programmatic mode (`copilot -p`), one process per turn.
// Basic support: the reply is the CLI's plain-text output; Meowstro MCP tools and session resume are not
// wired up yet (the CLI's MCP configuration flags are not confirmed).
type Copilot struct{}

func (Copilot) Args(spec Spec) []string {
	args := []string{"-p", spec.Prompt, "-s", "--no-ask-user"}
	if spec.PermissionMode == "bypass" || spec.PermissionMode == "accept_edits" || spec.PermissionMode == "" || spec.PermissionMode == "ask" {
		// Non-interactive runs deny anything needing approval, so tools must be pre-allowed.
		args = append(args, "--allow-all-tools")
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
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
	prompt := spec.Prompt
	if spec.SystemPrompt != "" {
		spec.Prompt = spec.SystemPrompt + "\n\n---\n\n" + prompt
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
	if t := strings.TrimSpace(out.String()); t != "" {
		emit(Event{Kind: EvText, Text: t})
	}
	emit(Event{Kind: EvDone})
	return nil
}
