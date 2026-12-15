package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAgy writes an `agy` shell script that records its arguments in args.txt and prints stdout, then exits.
func fakeAgy(t *testing.T, body string, exit int) (script, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	script = filepath.Join(dir, "agy")
	src := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + argsFile + "'\nprintf -- '---\\n' >> '" + argsFile + "'\ncat <<'EOF'\n" + body + "\nEOF\n"
	src += "exit " + string(rune('0'+exit)) + "\n"
	os.WriteFile(script, []byte(src), 0o755)
	return
}

type agyRun struct {
	events  []Event
	session string
	text    string
	done    *Event
}

func runAgy(t *testing.T, script string, spec Spec) (agyRun, error) {
	t.Helper()
	spec.Command = script
	var r agyRun
	err := Agy{}.Run(context.Background(), spec, func(e Event) {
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

const agyStream = `{"event":"init","cwd":"/w","tools":["run_command"],"permission_mode":"auto","model":"gemini-3.6-flash-high"}
{"event":"step_update","conversation_id":"conv-1","step_index":0,"state":"DONE","step_type":"user_input"}
{"event":"step_update","conversation_id":"conv-1","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"cmd":"ls"}}}
{"event":"step_update","conversation_id":"conv-1","step_index":1,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"cmd":"ls"},"output":"a.txt"}}
{"event":"step_update","conversation_id":"conv-1","step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"Hel"}
{"event":"step_update","conversation_id":"conv-1","step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"lo"}
{"event":"result","conversation_id":"conv-1","status":"SUCCESS","response":"Hello","duration_seconds":1.2,"num_turns":1,"usage":{"input_tokens":3,"output_tokens":2}}`

func TestAgyTurn(t *testing.T) {
	script, argsFile := fakeAgy(t, agyStream, 0)
	r, err := runAgy(t, script, Spec{Prompt: "hi", SystemPrompt: "SYSTEM", Model: "gemini-3.6-flash-high", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if r.session != "conv-1" || r.text != "Hello" || r.done == nil || r.done.IsError {
		t.Fatalf("session %q text %q done %+v", r.session, r.text, r.done)
	}
	var tool, res, deltas int
	for _, e := range r.events {
		switch e.Kind {
		case EvToolUse:
			tool++
			if e.Name != "run_command" || !strings.Contains(string(e.Input), `"cmd":"ls"`) {
				t.Fatalf("tool use %+v", e)
			}
		case EvToolResult:
			res++
			if e.Text != "a.txt" {
				t.Fatalf("tool result %+v", e)
			}
		case EvTextDelta:
			deltas++
		}
	}
	if tool != 1 || res != 1 || deltas != 2 {
		t.Fatalf("tool %d result %d deltas %d", tool, res, deltas)
	}
	b, _ := os.ReadFile(argsFile)
	a := string(b)
	for _, want := range []string{"-p\nSYSTEM", "--output-format\nstream-json", "--model\ngemini-3.6-flash-high", "--effort\nhigh", "--dangerously-skip-permissions\n"} {
		if !strings.Contains(a, want) {
			t.Fatalf("missing %q in args:\n%s", want, a)
		}
	}
	if strings.Contains(a, "\n--mode\n") { // the whole argument: --model is fine
		t.Fatalf("--mode auto soft-denies MCP tools in print mode; it must not be passed:\n%s", a)
	}
	if strings.Contains(a, "--conversation") {
		t.Fatalf("first turn must not resume:\n%s", a)
	}
	// second turn resumes and does not repeat the system prompt
	script2, args2 := fakeAgy(t, agyStream, 0)
	if _, err := runAgy(t, script2, Spec{Prompt: "again", SystemPrompt: "SYSTEM", ProviderSessionID: "conv-1"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(args2)
	if !strings.Contains(string(b), "--conversation\nconv-1") || strings.Contains(string(b), "SYSTEM") {
		t.Fatalf("resume args:\n%s", b)
	}
}

func TestAgyNestedPayloads(t *testing.T) {
	body := `{"event":"step_update","step_update":{"conversation_id":"c9","step_index":0,"state":"DONE","step_type":"agent_response","text_delta":"nested"}}
{"event":"result","data":{"conversation_id":"c9","status":"SUCCESS","response":"nested"}}`
	script, _ := fakeAgy(t, body, 0)
	r, err := runAgy(t, script, Spec{Prompt: "x"})
	if err != nil || r.session != "c9" || r.text != "nested" || r.done == nil || r.done.IsError {
		t.Fatalf("err %v session %q text %q done %+v", err, r.session, r.text, r.done)
	}
}

func TestAgyResultOnlyAndErrors(t *testing.T) {
	script, _ := fakeAgy(t, `{"event":"result","conversation_id":"c1","status":"SUCCESS","response":"only result"}`, 0)
	if r, err := runAgy(t, script, Spec{Prompt: "x"}); err != nil || r.text != "only result" {
		t.Fatalf("err %v text %q", err, r.text)
	}
	script, _ = fakeAgy(t, `{"event":"result","conversation_id":"c1","status":"ERROR","error":"quota exceeded"}`, 1)
	r, err := runAgy(t, script, Spec{Prompt: "x"})
	if err != nil || r.done == nil || !r.done.IsError || !strings.Contains(r.done.Text, "quota exceeded") {
		t.Fatalf("err %v done %+v", err, r.done)
	}
	script, _ = fakeAgy(t, `{"event":"result","status":"WAITING"}`, 0)
	if r, _ := runAgy(t, script, Spec{Prompt: "x"}); r.done == nil || !r.done.IsError {
		t.Fatalf("WAITING must be an error: %+v", r.done)
	}
}

func TestAgyAuthRequired(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agy")
	os.WriteFile(script, []byte("#!/bin/sh\necho 'Error: authentication required' >&2\nexit 1\n"), 0o755)
	_, err := runAgy(t, script, Spec{Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "sign in again") {
		t.Fatalf("err %v", err)
	}
}

// A turn that exits without a result event and without text must fail, with the CLI's reason, not end quietly idle.
func TestAgyEndsWithoutResultIsError(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agy")
	os.WriteFile(script, []byte("#!/bin/sh\necho 'cascade cancelled: McpTool soft-denied' >&2\nexit 3\n"), 0o755)
	_, err := runAgy(t, script, Spec{Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "agy ended without a result") || !strings.Contains(err.Error(), "soft-denied") {
		t.Fatalf("err %v", err)
	}
	// exit 0, nothing on stdout or stderr: still an error
	script, _ = fakeAgy(t, "", 0)
	if _, err := runAgy(t, script, Spec{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "agy ended without a result") {
		t.Fatalf("silent exit 0 must be an error, got %v", err)
	}
}

// Streamed text with exit 0 and no result event is the answer, not an error.
func TestAgyStreamedTextWithoutResultIsDone(t *testing.T) {
	body := `{"event":"step_update","conversation_id":"c2","step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"streamed"}`
	script, _ := fakeAgy(t, body, 0)
	r, err := runAgy(t, script, Spec{Prompt: "x"})
	if err != nil || r.text != "streamed" || r.done == nil || r.done.IsError {
		t.Fatalf("err %v text %q done %+v", err, r.text, r.done)
	}
}

func TestAgyWritesMCPConfigAndExcludesIt(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git: %v %s", err, out)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "agy")
	cfg := filepath.Join(repo, ".agents", "mcp_config.json")
	// the script checks the config exists while the turn runs
	os.WriteFile(script, []byte("#!/bin/sh\ncp '"+cfg+"' '"+filepath.Join(dir, "seen.json")+"'\necho '{\"event\":\"result\",\"status\":\"SUCCESS\",\"response\":\"ok\"}'\n"), 0o755)
	if _, err := runAgy(t, script, Spec{Prompt: "x", Cwd: repo, MCPURL: "http://127.0.0.1:1/mcp/a1"}); err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(filepath.Join(dir, "seen.json"))
	if err != nil || !strings.Contains(string(seen), "http://127.0.0.1:1/mcp/a1") || !strings.Contains(string(seen), "mcpServers") {
		t.Fatalf("config during turn: %v %s", err, seen)
	}
	if _, err := os.Stat(cfg); err == nil {
		t.Fatal("config should be removed after the turn")
	}
	ex, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if !strings.Contains(string(ex), "/.agents/") {
		t.Fatalf("exclude: %s", ex)
	}
}

func TestAgyProtocol(t *testing.T) {
	a, err := ForProtocol("agy-cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.(Agy); !ok || SupportsImages("agy-cli") {
		t.Fatalf("adapter %T", a)
	}
}

func TestAgyRealErrorEnvelope(t *testing.T) {
	// verbatim shape printed by agy 1.5.31 when signed out: the payload is nested under "result"
	body := `{"event":"result","result":{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out","duration_seconds":0,"num_turns":0,"usage":{"input_tokens":0},"finished_reason":"error"}}`
	script, _ := fakeAgy(t, body, 1)
	r, err := runAgy(t, script, Spec{Prompt: "x"})
	if err != nil || r.done == nil || !r.done.IsError || !strings.Contains(r.done.Text, "sign in again") {
		t.Fatalf("err %v done %+v", err, r.done)
	}
}
