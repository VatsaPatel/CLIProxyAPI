package executor

import (
	"context"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	sigcompat "github.com/router-for-me/CLIProxyAPI/v8/internal/signature"
)

func TestClaudeUpstreamDropsProxyReasoningStateFromGeminiTurns(t *testing.T) {
	body := []byte(`{"model":"claude-opus-5-5","messages":[` +
		`{"role":"user","content":"run uname"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"Bash","input":{"command":"uname -s"}},{"type":"redacted_thinking","data":"` + sigcompat.ProxyReasoningStatePrefix + `e30="}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"Linux"}]}]}`)

	out := sanitizeClaudeMessagesForClaudeUpstreamWithDebug(context.Background(), body, "claude-opus-5-5")

	if strings.Contains(string(out), sigcompat.ProxyReasoningStatePrefix) {
		t.Fatalf("proxy reasoning state reached the Claude upstream: %s", out)
	}
	if got := ojson.GetBytes(out, "messages.1.content.0.type").String(); got != "tool_use" {
		t.Fatalf("assistant tool_use was not kept: %s", out)
	}
}
