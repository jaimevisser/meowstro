package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeOAuthToken(t *testing.T) {
	t.Parallel()
	if got := claudeOAuthToken([]string{"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-x", "CLAUDE_CONFIG_DIR=/nope"}); got != "sk-ant-x" {
		t.Fatalf("env token: %q", got)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"tok123"}}`), 0o600)
	if got := claudeOAuthToken([]string{"CLAUDE_CONFIG_DIR=" + dir}); got != "tok123" {
		t.Fatalf("file token: %q", got)
	}
}
