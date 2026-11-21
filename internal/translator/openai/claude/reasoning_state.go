package claude

import (
	"encoding/base64"
	"strings"

	"github.com/MoeForge/moego/ojson"
	sigcompat "github.com/router-for-me/CLIProxyAPI/v8/internal/signature"
)

// Gemini (via OpenRouter reasoning_details or Copilot reasoning_opaque) signs its tool calls and
// expects the signatures back on the assistant turn. Claude clients only replay opaque blocks they
// were given, so the state rides in a redacted_thinking block that only this translator reads.
const reasoningStatePrefix = sigcompat.ProxyReasoningStatePrefix

type openAIReasoningState struct {
	details []string
	opaque  strings.Builder
}

func (s *openAIReasoningState) capture(obj ojson.Result) {
	for _, item := range obj.Get("reasoning_details").Array() {
		if item.Get("type").String() == "reasoning.encrypted" && item.Get("data").String() != "" {
			s.details = append(s.details, strings.Clone(item.Raw))
		}
	}
	if opaque := obj.Get("reasoning_opaque"); opaque.Type == ojson.String {
		s.opaque.WriteString(opaque.String())
	}
}

func (s *openAIReasoningState) empty() bool {
	return s == nil || (len(s.details) == 0 && s.opaque.Len() == 0)
}

func (s *openAIReasoningState) redactedThinkingData() string {
	doc := ojson.NewDocString(`{}`)
	if len(s.details) > 0 {
		_ = doc.SetRaw("reasoning_details", "["+strings.Join(s.details, ",")+"]")
	}
	if s.opaque.Len() > 0 {
		_ = doc.Set("reasoning_opaque", s.opaque.String())
	}
	return reasoningStatePrefix + base64.StdEncoding.EncodeToString(doc.Bytes())
}

// decodeReasoningState returns the stored assistant fields, or ok=false for any other block.
func decodeReasoningState(data string) (ojson.Result, bool) {
	encoded, found := strings.CutPrefix(data, reasoningStatePrefix)
	if !found {
		return ojson.Result{}, false
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !ojson.ValidBytes(raw) {
		return ojson.Result{}, false
	}
	return ojson.ParseBytes(raw), true
}

func applyReasoningState(msgDoc *ojson.Doc, states []ojson.Result) {
	var details []string
	var opaque strings.Builder
	for _, state := range states {
		for _, item := range state.Get("reasoning_details").Array() {
			details = append(details, item.Raw)
		}
		opaque.WriteString(state.Get("reasoning_opaque").String())
	}
	if len(details) > 0 {
		_ = msgDoc.SetRaw("reasoning_details", "["+strings.Join(details, ",")+"]")
	}
	if opaque.Len() > 0 {
		_ = msgDoc.Set("reasoning_opaque", opaque.String())
	}
}
