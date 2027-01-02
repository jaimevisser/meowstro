package provider

// installHints is what a user runs to install each provider's CLI on a node (the Add account wizard and the
// per-node readiness chips show it when the CLI is missing).
var installHints = map[string]string{
	"claude":  "Install with: brew install --cask claude-code  (or: npm i -g @anthropic-ai/claude-code)",
	"copilot": "Install with: brew install copilot-cli gh",
	"agy":     "Install the Antigravity CLI (agy) from Google, then make sure it is on the PATH",
	"grok":    "Install with: brew install --cask grok-build  (or: curl -fsSL https://x.ai/cli/unified/install.sh | bash, which links grok into ~/.local/bin)",
}

// defaultCommands is the CLI an account of each provider runs when it sets no command of its own.
var defaultCommands = map[string]string{"claude": "claude", "copilot": "copilot", "agy": "agy", "grok": "grok"}

// InstallHint is how to install a provider's CLI ("" when there is no hint, e.g. the fake or the local model).
func InstallHint(provider string) string { return installHints[provider] }

// DefaultCommand is the CLI a provider's accounts run by default ("" = none: the fake, the local model).
func DefaultCommand(provider string) string { return defaultCommands[provider] }
