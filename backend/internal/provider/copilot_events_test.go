package provider

import (
	"strings"
	"testing"
)

func TestParseCopilotEvents(t *testing.T) {
	log := strings.Join([]string{
		`{"type":"user.message","data":{"content":"old run"}}`,
		`{"type":"session.usage_record","data":{"usage":{"model":"m","inputTokens":100,"outputTokens":5,"maxPromptTokens":900,"apiCallId":"old"}}}`,
		`{"type":"user.message","data":{"content":"this run"}}`,
		`{"type":"model.messages_snapshot","data":{"x":"` + strings.Repeat("y", 3<<20) + `"}}`,
		`{"type":"session.usage_record","data":{"apiCallIdFromUsageId":true,"usage":{"model":"m","inputTokens":24978,"outputTokens":6,"cacheReadTokens":5632,"cacheWriteTokens":10,"maxPromptTokens":872000,"apiCallId":"a1"}}}`,
		`{"type":"session.usage_record","agentId":"toolu_x","data":{"usage":{"model":"sub","inputTokens":7,"outputTokens":1}}}`,
		`{"type":"session.usage_record","data":{"usage":{"model":"m","inputTokens":30000,"outputTokens":9,"cacheReadTokens":24000,"maxPromptTokens":872000,"apiCallId":"a2"}}}`,
		`{"type":"session.shutdown","data":{}}`,
	}, "\n")
	c := ParseCopilotEvents(strings.NewReader(log)) // no trailing newline on purpose
	if len(c) != 2 {
		t.Fatalf("calls %+v", c)
	}
	if c[0].ID != "a1" || c[0].Input != 24978-5632-10 || c[0].CacheRead != 5632 || c[0].CacheWr != 10 || c[0].Window != 872000 {
		t.Fatalf("first %+v", c[0])
	}
	if c[1].Input != 6000 || c[1].Output != 9 {
		t.Fatalf("second %+v", c[1])
	}
	if ParseCopilotEvents(strings.NewReader("")) != nil {
		t.Fatal("empty")
	}
}

func TestCopilotSessionLog(t *testing.T) {
	if p := CopilotSessionLog([]string{"A=b", "COPILOT_HOME=/h/.copilot"}, "sid"); p != "/h/.copilot/session-state/sid/events.jsonl" {
		t.Fatal(p)
	}
}
