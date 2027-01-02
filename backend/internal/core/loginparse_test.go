package core

import "testing"

func TestExtractors(t *testing.T) {
	t.Parallel()
	gh := "\x1b[0;33m!\x1b[0m One-time code (\x1b[0;1;39m8B01-6E48\x1b[0m) copied to clipboard\r\n\x1b[0;1;39mOpen this URL\x1b[0m to continue in your web browser: https://github.com/login/device\r\n"
	if c := ExtractDeviceCode(gh); c != "8B01-6E48" {
		t.Fatal(c)
	}
	if u := ExtractURL(gh, nil); u != "https://github.com/login/device" {
		t.Fatal(u)
	}
	cl := "Browser didn't open? Use the url below to sign in (c to copy)\r\n\r\nhttps://claude.ai/oauth/authorize?code=true&client_id=abc&response_type=code&scope=user%3Ainference\r\n\r\nPaste code here if prompted >"
	if u := ExtractURL(cl, claudeAuthURL); u == "" || u[len(u)-1] == '>' {
		t.Fatal(u)
	}
	docs := "See https://docs.claude.com/en/docs/x then https://claude.ai/oauth/authorize?x=1"
	if u := ExtractURL(docs, claudeAuthURL); u != "https://claude.ai/oauth/authorize?x=1" {
		t.Fatal(u)
	}
	tok := "Your OAuth token (valid for 1 year):\r\n\r\nsk-ant-oat01-AbCdEf_123456789-abcdefghijklmnopqrstuvwxyz\r\n\r\nStore this token securely."
	if got := ExtractClaudeToken(tok); got != "sk-ant-oat01-AbCdEf_123456789-abcdefghijklmnopqrstuvwxyz" {
		t.Fatal(got)
	}
	wrapped := "sk-ant-oat01-AbCdEf_123456789-abcdef\r\nghijklmnopqrstuvwxyz\r\n"
	if got := ExtractClaudeToken(wrapped); got != "sk-ant-oat01-AbCdEf_123456789-abcdefghijklmnopqrstuvwxyz" {
		t.Fatal(got)
	}
}
