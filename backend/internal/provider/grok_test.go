package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeGrok writes a `grok` shell script that records its arguments in args.txt and the project MCP config it sees in
// seen.toml, prints stdout (and stderr) and exits with the given code.
func fakeGrok(t *testing.T, stdout, stderr string, exit string) (script, argsFile, seenFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	seenFile = filepath.Join(dir, "seen.toml")
	script = filepath.Join(dir, "grok")
	src := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + argsFile + "'\ncp .grok/config.toml '" + seenFile + "' 2>/dev/null\n" +
		"cat <<'EOF'\n" + stdout + "\nEOF\ncat >&2 <<'EOF'\n" + stderr + "\nEOF\nexit " + exit + "\n"
	os.WriteFile(script, []byte(src), 0o755)
	return
}

type grokRun struct {
	events  []Event
	session string
	text    string
	done    *Event
}

func runGrok(t *testing.T, script string, spec Spec) (grokRun, error) {
	t.Helper()
	spec.Command = script
	var r grokRun
	err := Grok{}.Run(context.Background(), spec, func(e Event) {
		r.events = append(r.events, e)
		switch e.Kind {
		case EvSession:
			r.session = e.SessionID
		case EvText:
			r.text += e.Text
		case EvDone:
			ev := e
			r.done = &ev
		}
	})
	return r, err
}

// the documented streaming-messages-json shape (14-headless-mode.md of the CLI's user guide)
const grokStream = `{"type":"system","subtype":"init","session_id":"s-from-stream","apiKeySource":"oauth","model":"grok-4.6","cwd":"/w","permissionMode":"bypassPermissions","mcp_servers":[{"name":"meowstro","status":"pending"}]}
{"type":"assistant","message":{"id":"msg_0","type":"message","role":"assistant","model":"grok-4.6","content":[{"type":"text","text":"Let me look."},{"type":"tool_use","id":"call_1","name":"read_file","input":{"path":"a.txt"}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":4,"cache_read_input_tokens":2,"cache_creation_input_tokens":0}},"parent_tool_use_id":null,"session_id":"s-from-stream"}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"hello","is_error":false}]},"parent_tool_use_id":null,"session_id":"s-from-stream"}
{"type":"assistant","message":{"id":"msg_1","type":"message","role":"assistant","model":"grok-4.6","content":[{"type":"text","text":"It says hello."}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":5}},"parent_tool_use_id":null,"session_id":"s-from-stream"}
{"type":"result","subtype":"success","is_error":false,"num_turns":2,"result":"It says hello.","stop_reason":"end_turn","total_cost_usd":0.0127,"usage":{"input_tokens":22,"output_tokens":9,"cache_read_input_tokens":2,"cache_creation_input_tokens":0},"session_id":"s-from-stream"}`

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestGrokTurn(t *testing.T) {
	script, argsFile, seenFile := fakeGrok(t, grokStream, "", "0")
	cwd := t.TempDir()
	if out, err := exec.Command("git", "-C", cwd, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	r, err := runGrok(t, script, Spec{Prompt: "hi", Cwd: cwd, SystemPrompt: "SYSTEM", Model: "grok-4.6", Effort: "high", MCPURL: "http://127.0.0.1:7/mcp/tok", AddDirs: []string{"/extra"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.text != "Let me look.It says hello." || r.done == nil || r.done.IsError || r.done.Text != "It says hello." {
		t.Fatalf("text %q done %+v", r.text, r.done)
	}
	// the first event is the session id we chose with -s, before any output
	if r.events[0].Kind != EvSession || !uuidRe.MatchString(r.events[0].SessionID) {
		t.Fatalf("first event %+v", r.events[0])
	}
	var tool, res, toks, usage int
	for _, e := range r.events {
		switch e.Kind {
		case EvToolUse:
			tool++
			if e.Name != "read_file" || e.ToolID != "call_1" || !strings.Contains(string(e.Input), `"path":"a.txt"`) {
				t.Fatalf("tool use %+v", e)
			}
		case EvToolResult:
			res++
			if e.ToolID != "call_1" || e.Text != "hello" {
				t.Fatalf("tool result %+v", e)
			}
		case EvTokens:
			toks++
		case EvUsage:
			usage++
			if e.CostUSD != 0.0127 {
				t.Fatalf("cost %+v", e)
			}
		}
	}
	if tool != 1 || res != 1 || toks != 3 || usage != 1 {
		t.Fatalf("tool %d result %d tokens %d usage %d", tool, res, toks, usage)
	}
	b, _ := os.ReadFile(argsFile)
	a := strings.Split(strings.TrimSpace(string(b)), "\n")
	joined := " " + strings.Join(a, " ") + " "
	for _, want := range []string{" -p hi ", " --output-format streaming-messages-json ", " --trust ", " --always-approve ", " --rules SYSTEM ", " -m grok-4.6 ", " --reasoning-effort high ", " --add-dir /extra ", " -s " + r.events[0].SessionID + " "} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q lack %q", joined, want)
		}
	}
	if strings.Contains(joined, " -r ") {
		t.Fatalf("a new session must not resume: %q", joined)
	}
	// MCP injection: the file existed during the run, with the per-agent URL, and is gone afterwards
	seen, _ := os.ReadFile(seenFile)
	if !strings.Contains(string(seen), "[mcp_servers.meowstro]") || !strings.Contains(string(seen), `url = "http://127.0.0.1:7/mcp/tok"`) {
		t.Fatalf("config seen by grok: %q", seen)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".grok")); !os.IsNotExist(err) {
		t.Fatalf(".grok left behind: %v", err)
	}
	if out, _ := exec.Command("git", "-C", cwd, "status", "--porcelain", "--untracked-files=all").Output(); len(out) > 0 {
		t.Fatalf("git sees changes: %s", out)
	}
	ex, _ := os.ReadFile(filepath.Join(cwd, ".git", "info", "exclude"))
	if !strings.Contains(string(ex), "/.grok/config.toml") {
		t.Fatalf("exclude: %s", ex)
	}
}

func TestGrokResume(t *testing.T) {
	script, argsFile, _ := fakeGrok(t, grokStream, "", "0")
	r, err := runGrok(t, script, Spec{Prompt: "again", ProviderSessionID: "sess-9"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(argsFile)
	joined := " " + strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", " ") + " "
	if !strings.Contains(joined, " -r sess-9 ") || strings.Contains(joined, " -s ") || strings.Contains(joined, " --rules ") {
		t.Fatalf("args %q", joined)
	}
	// the session id the stream reports is passed on
	if r.session != "s-from-stream" {
		t.Fatalf("session %q", r.session)
	}
}

func TestGrokExcludeTools(t *testing.T) {
	a := strings.Join(Grok{}.Args(Spec{Prompt: "x", ExcludeTools: []string{"bash", "web_search"}}), " ")
	if !strings.Contains(a, "--disallowed-tools bash,web_search") {
		t.Fatal(a)
	}
}

func TestGrokKeepsExistingProjectConfig(t *testing.T) {
	script, _, seenFile := fakeGrok(t, grokStream, "", "0")
	cwd := t.TempDir()
	os.MkdirAll(filepath.Join(cwd, ".grok"), 0o755)
	orig := "[permission]\nallow = [\"Read\"]"
	os.WriteFile(filepath.Join(cwd, ".grok", "config.toml"), []byte(orig), 0o644)
	if _, err := runGrok(t, script, Spec{Prompt: "hi", Cwd: cwd, MCPURL: "http://x/mcp"}); err != nil {
		t.Fatal(err)
	}
	seen, _ := os.ReadFile(seenFile)
	if !strings.Contains(string(seen), "[permission]") || !strings.Contains(string(seen), "[mcp_servers.meowstro]") {
		t.Fatalf("seen %q", seen)
	}
	got, _ := os.ReadFile(filepath.Join(cwd, ".grok", "config.toml"))
	if string(got) != orig {
		t.Fatalf("config not restored: %q", got)
	}
}

func TestGrokSignedOut(t *testing.T) {
	// a failed run writes no result line: the reason is on stderr and the exit code is not 0
	script, _, _ := fakeGrok(t, "", "Error: Not signed in. To authenticate without a browser, run:\n  grok login --device-code", "1")
	r, err := runGrok(t, script, Spec{Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "authentication required") || !strings.Contains(err.Error(), "Settings > Accounts") {
		t.Fatalf("err %v", err)
	}
	if r.done != nil {
		t.Fatalf("unexpected done %+v", r.done)
	}
	if r.session == "" {
		t.Fatal("the session id is known even when the run fails")
	}
}

func TestGrokErrorResult(t *testing.T) {
	out := `{"type":"system","subtype":"init","session_id":"s1"}
{"type":"result","subtype":"error_during_execution","is_error":true,"stop_reason":"cancelled","errors":["cancelled by hook"],"session_id":"s1"}`
	script, _, _ := fakeGrok(t, out, "", "1")
	r, err := runGrok(t, script, Spec{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if r.done == nil || !r.done.IsError || r.done.Text != "cancelled by hook" {
		t.Fatalf("done %+v", r.done)
	}
}

func TestGrokNoResult(t *testing.T) {
	// exit 0 with text but no result line: the text is the answer
	assist := `{"type":"assistant","message":{"id":"m","role":"assistant","content":[{"type":"text","text":"partial"}]},"session_id":"s1"}`
	script, _, _ := fakeGrok(t, assist, "", "0")
	r, err := runGrok(t, script, Spec{Prompt: "hi"})
	if err != nil || r.done == nil || r.done.IsError || r.text != "partial" {
		t.Fatalf("err %v done %+v text %q", err, r.done, r.text)
	}
	// exit 1 with text but no result: the run failed
	script, _, _ = fakeGrok(t, assist, "boom happened", "1")
	if _, err := runGrok(t, script, Spec{Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "boom happened") {
		t.Fatalf("err %v", err)
	}
	// exit 0 with nothing at all
	script, _, _ = fakeGrok(t, "plain words, not JSON", "", "0")
	if _, err := runGrok(t, script, Spec{Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "plain words") {
		t.Fatalf("err %v", err)
	}
	// the binary is missing
	if _, err := runGrok(t, filepath.Join(t.TempDir(), "nope"), Spec{Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "grok:") {
		t.Fatalf("err %v", err)
	}
}

func TestGrokContextDelivery(t *testing.T) {
	if ContextDelivery("grok-cli") != DeliveryEveryTurn {
		t.Fatal(ContextDelivery("grok-cli"))
	}
	if _, err := ForProtocol("grok-cli"); err != nil {
		t.Fatal(err)
	}
	if SupportsImages("grok-cli") {
		t.Fatal("images are not verified for grok")
	}
}
