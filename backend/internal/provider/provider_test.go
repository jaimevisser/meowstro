package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseClaudeLines(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"file.txt"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"abc","total_cost_usd":0.12}`,
	}
	var kinds []string
	for _, l := range lines {
		for _, e := range ParseClaudeLine([]byte(l)) {
			kinds = append(kinds, e.Kind)
		}
	}
	want := "session,text,tool_use,tool_result,session,usage,done"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("got %v want %s", kinds, want)
	}
}

func TestClaudeArgs(t *testing.T) {
	a := Claude{}.Args(Spec{Prompt: "hi", ProviderSessionID: "s1", MCPURL: "http://x/mcp/t", PermissionMode: "ask", SystemPrompt: "sys"})
	j := strings.Join(a, " ")
	for _, want := range []string{"--resume s1", "--permission-prompt-tool mcp__meowstro__approve", "--append-system-prompt sys", "--mcp-config", "stream-json"} {
		if !strings.Contains(j, want) {
			t.Errorf("missing %q in %s", want, j)
		}
	}
	if strings.Contains(strings.Join(Claude{}.Args(Spec{Prompt: "x", PermissionMode: "bypass"}), " "), "permission-prompt-tool") {
		t.Error("bypass should not use prompt tool")
	}
}

func TestClaudeDefaultsToNoApprovals(t *testing.T) {
	args := strings.Join(Claude{}.Args(Spec{Prompt: "x", MCPURL: "http://x/mcp/t"}), " ")
	if !strings.Contains(args, "--dangerously-skip-permissions") || strings.Contains(args, "permission-prompt-tool") {
		t.Fatalf("default must not prompt for approval: %s", args)
	}
}

func TestExcludedBuiltinTools(t *testing.T) {
	c := strings.Join(Claude{}.Args(Spec{Prompt: "x", ExcludeTools: []string{"Bash", "BashOutput"}}), " ")
	if !strings.Contains(c, "--disallowedTools Bash,BashOutput") {
		t.Fatalf("claude: %s", c)
	}
	cp := strings.Join(Copilot{}.Args(Spec{Prompt: "x", ExcludeTools: []string{"bash", "read_bash"}}), " ")
	if !strings.Contains(cp, "--excluded-tools bash read_bash") {
		t.Fatalf("copilot: %s", cp)
	}
}

func TestCopilotHeadlessAllowsToolsAndPaths(t *testing.T) {
	for _, mode := range []string{"", "bypass", "ask", "accept_edits"} {
		cp := strings.Join(Copilot{}.Args(Spec{Prompt: "x", PermissionMode: mode}), " ")
		if !strings.Contains(cp, "--allow-all-tools") || !strings.Contains(cp, "--allow-all-paths") {
			t.Fatalf("mode %q: headless copilot must pre-allow tools and paths: %s", mode, cp)
		}
	}
}

func TestCopilotGetsMeowstroToys(t *testing.T) {
	args := Copilot{}.Args(Spec{Prompt: "x", MCPURL: "http://127.0.0.1:1/mcp/tok"})
	j := strings.Join(args, " ")
	if !strings.Contains(j, "--additional-mcp-config") || !strings.Contains(j, `"url":"http://127.0.0.1:1/mcp/tok"`) {
		t.Fatalf("copilot must attach the Meowstro MCP server: %s", j)
	}
}

func TestCopilotSessions(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "copilot")
	// echoes its arguments so the test can see what was sent
	os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755)
	run := func(sess string) (string, string) {
		var text, id string
		err := Copilot{}.Run(context.Background(), Spec{Command: script, Prompt: "hello", SystemPrompt: "SYSTEM", ProviderSessionID: sess}, func(e Event) {
			switch e.Kind {
			case EvText:
				text = e.Text
			case EvSession:
				id = e.SessionID
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return text, id
	}
	first, id := run("")
	if id == "" || !strings.Contains(first, "SYSTEM") || !strings.Contains(first, "--session-id\n"+id) {
		t.Fatalf("first turn must create the session and send the system context once: id=%q\n%s", id, first)
	}
	second, id2 := run(id)
	if id2 != "" || strings.Contains(second, "SYSTEM") || !strings.Contains(second, "--session-id\n"+id) {
		t.Fatalf("later turns must resume without the system context: id2=%q\n%s", id2, second)
	}
}

func TestClaudeImages(t *testing.T) {
	spec := Spec{Prompt: "what is this?", Images: []Image{{ID: "a", Mime: "image/png", Data: []byte("PNG")}}}
	args := Claude{}.Args(spec)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--input-format stream-json") || strings.Contains(joined, "what is this?") || args[0] != "-p" || args[1] != "--input-format" {
		t.Fatalf("args %v", args)
	}
	var msg struct {
		Type    string
		Message struct {
			Role    string
			Content []struct {
				Type, Text string
				Source     struct{ Type, Media_type, Data string }
			}
		}
	}
	line := Claude{}.StdinMessage(spec)
	if line[len(line)-1] != '\n' {
		t.Fatal("stdin message must end with a newline")
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		t.Fatal(err)
	}
	c := msg.Message.Content
	if msg.Type != "user" || msg.Message.Role != "user" || len(c) != 2 || c[0].Type != "text" || c[0].Text != "what is this?" ||
		c[1].Type != "image" || c[1].Source.Type != "base64" || c[1].Source.Media_type != "image/png" || c[1].Source.Data != base64.StdEncoding.EncodeToString([]byte("PNG")) {
		t.Fatalf("stdin message %s", line)
	}
	// without images the prompt stays a plain -p argument
	plain := Claude{}.Args(Spec{Prompt: "hi"})
	if plain[1] != "hi" || strings.Contains(strings.Join(plain, " "), "--input-format") {
		t.Fatalf("plain args %v", plain)
	}
	if !SupportsImages("claude-headless") || !SupportsImages("copilot-cli") || !SupportsImages("fake") || SupportsImages("acp-none") {
		t.Fatal("SupportsImages")
	}
}

func TestCopilotImages(t *testing.T) {
	paths, cleanup, err := writeImages([]Image{{Mime: "image/png", Data: []byte("a")}, {Mime: "image/jpeg", Data: []byte("b")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], ".png") || !strings.HasSuffix(paths[1], ".jpg") {
		t.Fatalf("paths %v", paths)
	}
	if b, err := os.ReadFile(paths[1]); err != nil || string(b) != "b" {
		t.Fatalf("file content %q %v", b, err)
	}
	args := Copilot{}.Args(Spec{Prompt: "hi", imageFiles: paths})
	n := 0
	for i, a := range args {
		if a == "--attachment" && args[i+1] == paths[n] {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("args %v", args)
	}
	cleanup()
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatal("temp images not deleted")
	}
}

// A CLI that printed its result but does not exit (a child keeps it alive) must not hang the turn.
func TestClaudeRunKillsLingeringProcess(t *testing.T) {
	old := claudeExitGrace
	claudeExitGrace = 300 * time.Millisecond
	defer func() { claudeExitGrace = old }()
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	os.WriteFile(script, []byte("#!/bin/sh\necho '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"ok\",\"session_id\":\"s1\"}'\nexec sleep 30\n"), 0o755)
	var got []Event
	start := time.Now()
	err := Claude{}.Run(context.Background(), Spec{Command: script, Cwd: dir, Env: os.Environ(), Prompt: "hi"}, func(ev Event) { got = append(got, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("turn took %v", time.Since(start))
	}
	if len(got) == 0 || got[len(got)-1].Kind != EvDone || got[len(got)-1].Text != "ok" {
		t.Fatalf("events %+v", got)
	}
}

// A stray child that holds the CLI's stdout open after the CLI exited must not hang the turn either, and a
// cancelled turn returns promptly.
func TestClaudeRunStrayChildAndCancel(t *testing.T) {
	old := claudeExitGrace
	claudeExitGrace = 300 * time.Millisecond
	defer func() { claudeExitGrace = old }()
	dir := t.TempDir()
	script := filepath.Join(dir, "claude")
	os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\necho '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"ok\"}'\n"), 0o755)
	start := time.Now()
	if err := (Claude{}).Run(context.Background(), Spec{Command: script, Cwd: dir, Env: os.Environ(), Prompt: "hi"}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("stray child hung the turn: %v", time.Since(start))
	}
	// cancel: a CLI that never prints anything
	os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\nsleep 30\n"), 0o755)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start = time.Now()
	err := Claude{}.Run(ctx, Spec{Command: script, Cwd: dir, Env: os.Environ(), Prompt: "hi"}, func(Event) {})
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("cancel: err=%v after %v", err, time.Since(start))
	}
}

func TestClaudeTokens(t *testing.T) {
	a := ParseClaudeLine([]byte(`{"type":"assistant","message":{"id":"m1","model":"claude-x","usage":{"input_tokens":3,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":7},"content":[{"type":"text","text":"hi"}]}}`))
	if len(a) != 2 || a[0].Kind != EvTokens || a[0].MsgID != "m1" || a[0].Model != "claude-x" || a[0].Tokens.Context() != 110 || a[0].Tokens.Output != 5 {
		t.Fatalf("assistant: %+v", a)
	}
	r := ParseClaudeLine([]byte(`{"type":"result","subtype":"success","result":"ok","usage":{"input_tokens":1,"output_tokens":2}}`))
	if len(r) != 2 || r[0].Kind != EvTokens || !r[0].Final || r[0].Tokens.Output != 2 {
		t.Fatalf("result: %+v", r)
	}
}

func TestParseClaudeCompactBoundary(t *testing.T) {
	for _, l := range []string{
		`{"type":"system","subtype":"compact_boundary","session_id":"s","compact_metadata":{"trigger":"manual","pre_tokens":100000,"post_tokens":8988}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{"trigger":"manual","preTokens":100000,"postTokens":8988}}`,
	} {
		var got int64
		for _, e := range ParseClaudeLine([]byte(l)) {
			if e.Kind == EvCompacted {
				got = e.ContextTokens
			}
		}
		if got != 8988 {
			t.Fatalf("post-compact size %d from %s", got, l)
		}
	}
	for _, e := range ParseClaudeLine([]byte(`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":5}}`)) {
		if e.Kind == EvCompacted {
			t.Fatalf("no post size reported, no event: %+v", e)
		}
	}
}

func TestMCPServersInConfig(t *testing.T) {
	spec := Spec{Prompt: "x", MCPURL: "http://x/mcp/t", MCPServers: []MCPServer{
		{Name: "playwright", Type: "stdio", Command: "npx", Args: []string{"@playwright/mcp@latest"}, Env: map[string]string{"K": "v"}},
		{Name: "web", Type: "http", URL: "http://h/mcp", Headers: map[string]string{"Authorization": "Bearer z"}},
	}}
	cfg, ok := mcpConfig(spec, "stdio", false)
	if !ok {
		t.Fatal("no config")
	}
	var got struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cfg), &got); err != nil {
		t.Fatal(err)
	}
	pw := got.MCPServers["playwright"]
	if pw["type"] != "stdio" || pw["command"] != "npx" || got.MCPServers["web"]["type"] != "http" || got.MCPServers["meowstro"]["url"] != "http://x/mcp/t" {
		t.Fatalf("config %s", cfg)
	}
	if !strings.Contains(strings.Join(Claude{}.Args(spec), " "), "playwright") || !strings.Contains(strings.Join(Copilot{}.Args(spec), " "), `"type":"local"`) {
		t.Fatal("servers not passed to claude/copilot args")
	}
	if _, ok := mcpConfig(Spec{}, "stdio", false); ok {
		t.Fatal("empty spec must not produce a config")
	}
}
