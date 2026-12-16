package claude

import (
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestGeminiToolCallSignaturesRoundTripThroughClaudeHistory(t *testing.T) {
	events := runStream(t, streamReq,
		`{"id":"g1","model":"gemini-4-neon","choices":[{"index":0,"delta":{"role":"assistant","reasoning_details":[{"type":"reasoning.encrypted","data":"SIG-OR","format":"google-gemini-v1","id":"call_1","index":0}]},"finish_reason":null}]}`,
		`{"id":"g1","model":"gemini-4-neon","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"Bash","arguments":"{\"command\":\"uname -s\"}"}}],"reasoning_opaque":"SIG-COPILOT"},"finish_reason":null}]}`,
		`{"id":"g1","model":"gemini-4-neon","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
	)
	var data string
	for _, e := range events {
		if e.Type == "content_block_start" && ojson.Get(e.Payload, "content_block.type").String() == "redacted_thinking" {
			data = ojson.Get(e.Payload, "content_block.data").String()
		}
	}
	if !strings.HasPrefix(data, reasoningStatePrefix) {
		t.Fatalf("tool-call turn did not carry Gemini signatures to the client: %+v", events)
	}

	request := `{"model":"gemini-4-neon","max_tokens":100,"messages":[` +
		`{"role":"user","content":"run uname"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"Bash","input":{"command":"uname -s"}},{"type":"redacted_thinking","data":"` + data + `"}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"Linux"}]}]}`
	out, err := ConvertClaudeRequestToOpenAI("gemini-4-neon", []byte(request), true)
	if err != nil {
		t.Fatalf("convert request: %v", err)
	}
	var assistant ojson.Result
	for _, message := range ojson.GetBytes(out, "messages").Array() {
		if message.Get("role").String() == "assistant" {
			assistant = message
		}
	}
	if got := assistant.Get("reasoning_details.0.data").String(); got != "SIG-OR" {
		t.Fatalf("replayed reasoning_details data = %q, want SIG-OR; assistant=%s", got, assistant.Raw)
	}
	if got := assistant.Get("reasoning_details.0.id").String(); got != "call_1" {
		t.Fatalf("replayed reasoning_details id = %q, want call_1", got)
	}
	if got := assistant.Get("reasoning_opaque").String(); got != "SIG-COPILOT" {
		t.Fatalf("replayed reasoning_opaque = %q, want SIG-COPILOT", got)
	}
}

func TestGeminiReasoningOpaqueOmitsPlaceholderAndEnablesParallelToolCalls(t *testing.T) {
	state := &openAIReasoningState{}
	state.opaque.WriteString("SIG-COPILOT")
	data := state.redactedThinkingData()
	req := `{"model":"gemini-4-neon","max_tokens":100,"thinking":{"type":"adaptive"},"output_config":{"effort":"high"},"tools":[{"name":"Bash","description":"run","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"run"},{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"Bash","input":{"command":"ls"}},{"type":"redacted_thinking","data":"` + data + `"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"ok"}]}]}`
	out, err := ConvertClaudeRequestToOpenAIWithCompat("gemini-4-neon", []byte(req), true)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	assistant := ojson.GetBytes(out, "messages.1")
	if assistant.Get("reasoning_opaque").String() != "SIG-COPILOT" {
		t.Fatalf("expected reasoning_opaque=SIG-COPILOT, got %s", assistant.Raw)
	}
	if assistant.Get("reasoning_content").Exists() {
		t.Fatalf("expected no placeholder reasoning_content when reasoning_opaque is present, got %s", assistant.Raw)
	}
	if !ojson.GetBytes(out, "parallel_tool_calls").Bool() {
		t.Fatalf("expected parallel_tool_calls=true when tools present and parallel not disabled, got %s", string(out))
	}
}
