package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Grok runs xAI's Grok Build CLI headless: `grok -p "<prompt>" --output-format streaming-messages-json`, one
// process per turn. A new session is created with a UUID chosen here (`-s <uuid>`), so the session id is known
// before the first output and survives a run that fails without a result line; later turns pass it to `-r`.
// The Meowstro MCP server is attached through the project file <cwd>/.grok/config.toml (written before the turn,
// restored or removed afterwards, excluded from git) and `--trust`, because Grok only starts project-scoped MCP
// servers in a trusted folder.
//
// Verified signed out on grok 2.0.31 (docs/providers.md, Grok Build): the flags above, `whoami --format json`,
// `usage --json`'s signed-out error, the project MCP config and `--trust`. The stream shape comes from the
// documentation that ships with the CLI (~/.grok/docs/user-guide/14-headless-mode.md); no turn was run, because
// there is no signed-in account. streaming-messages-json is the Claude Messages stream-json shape, so the Claude
// line parser is reused.
type Grok struct{}

// Args builds the arguments for a turn (exported for tests).
func (Grok) Args(spec Spec) []string {
	args := []string{"-p", spec.Prompt, "--output-format", "streaming-messages-json", "--trust", "--always-approve", "--no-memory"}
	if spec.ProviderSessionID != "" {
		args = append(args, "-r", spec.ProviderSessionID)
	}
	if spec.SystemPrompt != "" {
		args = append(args, "--rules", spec.SystemPrompt)
	}
	if spec.Model != "" {
		args = append(args, "-m", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--reasoning-effort", spec.Effort)
	}
	for _, d := range spec.AddDirs {
		args = append(args, "--add-dir", d)
	}
	if len(spec.ExcludeTools) > 0 {
		args = append(args, "--disallowed-tools", strings.Join(spec.ExcludeTools, ","))
	}
	return args
}

// grokMCPConfig adds the per-agent Meowstro server to <cwd>/.grok/config.toml and returns the undo: the original
// file is put back (a repo may track one), or the file and the empty .grok dir are removed. The file is kept out of
// git when this call created it.
func grokMCPConfig(cwd, url string) (cleanup func()) {
	if cwd == "" || url == "" {
		return func() {}
	}
	dir := filepath.Join(cwd, ".grok")
	path := filepath.Join(dir, "config.toml")
	orig, rerr := os.ReadFile(path)
	existed := rerr == nil
	if rerr != nil && !os.IsNotExist(rerr) {
		return func() {}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return func() {}
	}
	body := string(orig)
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += "\n[mcp_servers.meowstro]\nurl = " + strconv.Quote(url) + "\nenabled = true\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return func() {}
	}
	if !existed {
		excludeFromGit(cwd, "/.grok/config.toml")
	}
	return func() {
		if existed {
			os.WriteFile(path, orig, 0o600)
			return
		}
		os.Remove(path)
		os.Remove(dir) // only goes when it is empty
	}
}

// excludeFromGit appends a pattern to the worktree's info/exclude unless it is already there.
func excludeFromGit(cwd, pattern string) {
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "--git-path", "info/exclude").Output()
	if err != nil {
		return
	}
	ex := strings.TrimSpace(string(out))
	if !filepath.IsAbs(ex) {
		ex = filepath.Join(cwd, ex)
	}
	if b, _ := os.ReadFile(ex); bytes.Contains(b, []byte("\n"+pattern+"\n")) {
		return
	}
	os.MkdirAll(filepath.Dir(ex), 0o755)
	if f, err := os.OpenFile(ex, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.WriteString("\n" + pattern + "\n")
		f.Close()
	}
}

// grokExitGrace is how long the CLI may take to exit after its result line (its background service can hold the
// closing line for a few seconds) before it is killed.
var grokExitGrace = 15 * time.Second

func (g Grok) Run(ctx context.Context, spec Spec, emit func(Event)) error {
	name := spec.Command
	if name == "" {
		name = "grok"
	}
	args := g.Args(spec) // a new session passes no -r: it is created below with a UUID of ours
	if spec.ProviderSessionID == "" {
		id := newUUID()
		args = append(args, "-s", id)
		emit(Event{Kind: EvSession, SessionID: id})
	}
	defer grokMCPConfig(spec.Cwd, spec.MCPURL)()

	cmd := exec.CommandContext(ctx, name, args...)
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
		return fmt.Errorf("grok: %v", err)
	}
	var raw strings.Builder // non-JSON stdout, for error messages
	doneSent, emittedText := false, false
	scanDone := make(chan struct{})
	resultSeen := make(chan struct{})
	go func() {
		defer close(scanDone)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			if !json.Valid(line) {
				raw.Write(line)
				raw.WriteByte('\n')
				continue
			}
			for _, ev := range grokLine(line) {
				if ev.Kind == EvText {
					emittedText = true
				}
				if ev.Kind == EvDone {
					if doneSent {
						continue
					}
					doneSent = true
					close(resultSeen)
				}
				emit(ev)
			}
		}
	}()
	select {
	case <-scanDone:
	case <-resultSeen:
		select {
		case <-scanDone:
		case <-time.After(grokExitGrace):
			cmd.Process.Kill()
		case <-ctx.Done():
			cmd.Process.Kill()
		}
	case <-ctx.Done():
		cmd.Process.Kill()
	}
	werr := cmd.Wait()
	<-scanDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if doneSent {
		return nil
	}
	// A failed run writes no result line: the reason is on stderr and the exit code is not 0.
	if werr == nil && emittedText {
		emit(Event{Kind: EvDone})
		return nil
	}
	msg := "grok ended without a result"
	if werr != nil {
		msg += " (" + werr.Error() + ")"
	}
	hint := agyTail(strings.TrimSpace(errb.String()))
	if hint == "" {
		hint = agyTail(strings.TrimSpace(raw.String()))
	}
	if hint != "" {
		msg += ": " + hint
	}
	return errors.New("grok: " + grokFriendly(msg))
}

// grokLine parses one stream line with the Claude parser; an error result without text gets its errors[] as text.
func grokLine(line []byte) []Event {
	evs := ParseClaudeLine(line)
	for i, e := range evs {
		if e.Kind != EvDone {
			continue
		}
		var m struct {
			Errors []string `json:"errors"`
		}
		if e.IsError && strings.TrimSpace(e.Text) == "" && json.Unmarshal(line, &m) == nil && len(m.Errors) > 0 {
			evs[i].Text = strings.Join(m.Errors, "; ")
		}
		if e.IsError {
			evs[i].Text = grokFriendly(evs[i].Text)
		}
	}
	return evs
}

// grokFriendly turns the CLI's sign-in error into a sentence that says what to do.
func grokFriendly(msg string) string {
	l := strings.ToLower(msg)
	if strings.Contains(l, "not signed in") || strings.Contains(l, "not logged in") || strings.Contains(l, "not authenticated") || strings.Contains(l, "authentication required") {
		return "authentication required: sign in again (Settings > Accounts)"
	}
	return msg
}
