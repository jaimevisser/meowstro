package provider

import (
	"strings"
	"testing"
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

func TestCopilotGetsMeowstroToys(t *testing.T) {
	args := Copilot{}.Args(Spec{Prompt: "x", MCPURL: "http://127.0.0.1:1/mcp/tok"})
	j := strings.Join(args, " ")
	if !strings.Contains(j, "--additional-mcp-config") || !strings.Contains(j, `"url":"http://127.0.0.1:1/mcp/tok"`) {
		t.Fatalf("copilot must attach the Meowstro MCP server: %s", j)
	}
}
