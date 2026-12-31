// Package provider adapts agent CLIs (Claude headless, ACP, a scripted fake) to one turn-based interface.
package provider

import (
	"context"
	"encoding/json"
	"fmt"
)

// Event kinds emitted during a turn.
const (
	EvSession    = "session"     // SessionID set
	EvText       = "text"        // complete assistant text block
	EvTextDelta  = "text_delta"  // streaming text
	EvToolUse    = "tool_use"    // Name, Input
	EvToolResult = "tool_result" // Text
	EvUsage      = "usage"       // CostUSD, tokens
	EvTokens     = "tokens"      // Tokens: one model call's usage (MsgID dedups repeats); Final = whole-turn totals
	EvCredits    = "credits"     // NanoAiu: the session's cumulative AI credits (Copilot), CreditsOK false = unknown
	EvCompacted  = "compacted"   // ContextTokens: the context size after a compaction (system compact_boundary)
	EvDone       = "done"        // turn finished; Text = final result, IsError
)

// Event is one normalized provider event.
type Event struct {
	Kind      string
	Text      string
	Name      string
	ToolID    string // links tool_use and tool_result
	Input     json.RawMessage
	SessionID string
	CostUSD   float64
	IsError   bool
	Tokens    *Tokens
	MsgID     string // EvTokens: provider message id (one API call can span several stream lines)
	Final     bool   // EvTokens: totals for the whole turn (fallback when no per-call events came)
	Model     string // EvTokens
	Window    int64  // EvTokens: the model's context window (prompt limit) when the provider reports it, 0 = unknown

	NanoAiu   int64 // EvCredits: cumulative nano AI credits of the provider session after this run
	CreditsOK bool  // EvCredits: the provider says the figure is complete
	CallInput int64 // EvCredits: total input tokens of the last model call (Copilot lastCallInputTokens), 0 = unknown

	ContextTokens int64 // EvCompacted: tokens in the context after the compaction
}

// Tokens is token usage as the provider reported it.
type Tokens struct{ Input, Output, CacheRead, CacheWrite int64 }

// Context is the total input of the call: what the model had in its context window.
func (t Tokens) Context() int64 { return t.Input + t.CacheRead + t.CacheWrite }

// Spec describes one turn.
type Spec struct {
	Command           string   // executable (account.command)
	Cwd               string   // working directory (worktree)
	Env               []string // full environment (account home etc.)
	Prompt            string
	ProviderSessionID string // resume id; empty = new session
	SystemPrompt      string // appended to the provider's system prompt
	MCPURL            string // per-agent MCP endpoint
	PermissionMode    string // ask | accept_edits | bypass
	Model             string
	MCPServers        []MCPServer // user-defined MCP servers to attach next to meowstro (Claude, Copilot)
	ExcludeTools      []string    // provider built-in tools to switch off (provider-specific names)
	Effort            string      // reasoning effort (providers that take it as a flag)
	AddDirs           []string    // extra directories the agent may access (e.g. an attached project worktree)
	Images            []Image     // images sent with this turn's prompt (only for adapters with SupportsImages)

	usageFile  string   // Copilot: --usage-output-file path
	imageFiles []string // Copilot: temp files holding Images, passed as --attachment
}

// Image is an image attached to a user message.
type Image struct {
	ID   string // attachment id
	Mime string
	Data []byte
}

// ImageCapable is implemented by adapters whose provider can take images in a prompt.
type ImageCapable interface{ SupportsImages() bool }

// SupportsImages reports whether the provider protocol can take images in chat (false for unknown protocols).
func SupportsImages(protocol string) bool {
	ad, err := ForProtocol(protocol)
	if err != nil {
		return false
	}
	c, ok := ad.(ImageCapable)
	return ok && c.SupportsImages()
}

// Adapter runs one turn, blocking until it finishes or ctx is cancelled.
type Adapter interface {
	Run(ctx context.Context, spec Spec, emit func(Event)) error
}

// LocalLLMProtocol is the protocol of the local model account (Ollama on demand). It serves the local_llm tool and
// is not an agent harness.
const LocalLLMProtocol = "local-llm"

// ForProtocol returns the adapter for a provider protocol.
func ForProtocol(protocol string) (Adapter, error) {
	switch protocol {
	case "claude-headless":
		return Claude{}, nil
	case "copilot-cli":
		return Copilot{}, nil
	case "agy-cli":
		return Agy{}, nil
	case "grok-cli":
		return Grok{}, nil
	case "fake":
		return Fake{}, nil
	case LocalLLMProtocol:
		return nil, fmt.Errorf("%s is a local model, not an agent harness: cats cannot run on it", LocalLLMProtocol)
	}
	return nil, fmt.Errorf("unsupported provider protocol %q", protocol)
}

// MCPServer is a user-defined MCP server (stdio: Command/Args/Env, http: URL/Headers).
type MCPServer struct {
	Name, Type, Command, URL string
	Args                     []string
	Env, Headers             map[string]string
}

// mcpEntry is the server's JSON config entry. stdioType is the provider's name for a stdio server; tools is
// set for Copilot, which wants an explicit tool filter.
func (m MCPServer) entry(stdioType string, tools bool) map[string]any {
	e := map[string]any{}
	if m.Type == "http" {
		e["type"] = "http"
		e["url"] = m.URL
		if len(m.Headers) > 0 {
			e["headers"] = m.Headers
		}
	} else {
		e["type"] = stdioType
		e["command"] = m.Command
		e["args"] = append([]string{}, m.Args...)
		if len(m.Env) > 0 {
			e["env"] = m.Env
		}
	}
	if tools {
		e["tools"] = []string{"*"}
	}
	return e
}

// mcpConfig builds the {"mcpServers": ...} JSON: meowstro (when url is set) plus the user's servers. ok is false
// when there is nothing to configure. The meowstro entry wins over a user server of the same name.
func mcpConfig(spec Spec, stdioType string, tools bool) (string, bool) {
	servers := map[string]any{}
	for _, m := range spec.MCPServers {
		servers[m.Name] = m.entry(stdioType, tools)
	}
	if spec.MCPURL != "" {
		e := map[string]any{"type": "http", "url": spec.MCPURL}
		if tools {
			e["tools"] = []string{"*"}
		}
		servers["meowstro"] = e
	}
	if len(servers) == 0 {
		return "", false
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": servers})
	return string(b), true
}
