package helps

import (
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

// A one-page PDF whose text layer reads "The secret code is PINEAPPLE-4471".
const testPDFBase64 = "JVBERi0xLjQKMSAwIG9iago8PCAvVHlwZSAvQ2F0YWxvZyAvUGFnZXMgMiAwIFIgPj4KZW5kb2JqCjIgMCBvYmoKPDwgL1R5cGUgL1BhZ2VzIC9LaWRzIFszIDAgUl0gL0NvdW50IDEgPj4KZW5kb2JqCjMgMCBvYmoKPDwgL1R5cGUgL1BhZ2UgL1BhcmVudCAyIDAgUiAvTWVkaWFCb3ggWzAgMCA2MTIgNzkyXSAvQ29udGVudHMgNCAwIFIgL1Jlc291cmNlcyA8PCAvRm9udCA8PCAvRjEgNSAwIFIgPj4gPj4gPj4KZW5kb2JqCjQgMCBvYmoKPDwgL0xlbmd0aCA2NCA+PgpzdHJlYW0KQlQgL0YxIDI0IFRmIDcyIDcyMCBUZCAoVGhlIHNlY3JldCBjb2RlIGlzIFBJTkVBUFBMRS00NDcxKSBUaiBFVAplbmRzdHJlYW0KZW5kb2JqCjUgMCBvYmoKPDwgL1R5cGUgL0ZvbnQgL1N1YnR5cGUgL1R5cGUxIC9CYXNlRm9udCAvSGVsdmV0aWNhID4+CmVuZG9iagp4cmVmCjAgNgowMDAwMDAwMDAwIDY1NTM1IGYgCjAwMDAwMDAwMDkgMDAwMDAgbiAKMDAwMDAwMDA1OCAwMDAwMCBuIAowMDAwMDAwMTE1IDAwMDAwIG4gCjAwMDAwMDAyNDEgMDAwMDAgbiAKMDAwMDAwMDM1NSAwMDAwMCBuIAp0cmFpbGVyCjw8IC9TaXplIDYgL1Jvb3QgMSAwIFIgPj4Kc3RhcnR4cmVmCjQyNQolJUVPRgo="

// Copilot's Gemini rejects any part but text and image_url with 400, so file parts must become
// text: a PDF's text layer when it has one, a note otherwise. Text and images stay untouched.
func TestNormalizeCopilotGeminiFileParts(t *testing.T) {
	doc := ojson.NewDocString(`{"messages":[{"role":"user","content":[
		{"type":"text","text":"read these"},
		{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}},
		{"type":"file","file":{"filename":"code.pdf","file_data":"data:application/pdf;base64,` + testPDFBase64 + `"}},
		{"type":"file","file":{"filename":"broken.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQK"}},
		{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}
	]},{"role":"user","content":"plain string stays"}]}`)
	NormalizeCopilotGeminiFilePartsDoc(doc)

	parts := doc.Get("messages.0.content").Array()
	for i, p := range parts {
		if typ := p.Get("type").String(); typ != "text" && typ != "image_url" {
			t.Fatalf("part %d still has type %q", i, typ)
		}
	}
	if parts[0].Get("text").String() != "read these" || parts[1].Get("type").String() != "image_url" {
		t.Fatalf("text and image parts must stay unchanged: %s", doc.Get("messages.0.content").Raw)
	}
	if got := parts[2].Get("text").String(); !strings.Contains(got, "PINEAPPLE-4471") {
		t.Fatalf("PDF text layer missing: %q", got)
	}
	if got := parts[3].Get("text").String(); !strings.Contains(got, "no text layer") {
		t.Fatalf("PDF without text needs a note, got %q", got)
	}
	if got := parts[4].Get("text").String(); !strings.Contains(got, "input_audio") {
		t.Fatalf("other part types need a note, got %q", got)
	}
	if doc.Get("messages.1.content").String() != "plain string stays" {
		t.Fatal("string content must stay unchanged")
	}
}

// Copilot's Gemini cannot see images inside tool messages, so they move to one user message
// after the run of tool messages, keeping tool messages right after their tool calls.
func TestRelayCopilotGeminiToolImages(t *testing.T) {
	doc := ojson.NewDocString(`{"messages":[
		{"role":"user","content":"look"},
		{"role":"assistant","content":"","tool_calls":[{"id":"a"},{"id":"b"}]},
		{"role":"tool","tool_call_id":"a","content":[{"type":"text","text":"Read image A"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},
		{"role":"tool","tool_call_id":"b","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,BBBB"}}]},
		{"role":"assistant","content":"done"}
	]}`)
	RelayCopilotGeminiToolImagesDoc(doc)

	msgs := doc.Get("messages").Array()
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i] = m.Get("role").String()
	}
	if strings.Join(roles, ",") != "user,assistant,tool,tool,user,assistant" {
		t.Fatalf("roles = %v", roles)
	}
	for _, i := range []int{2, 3} {
		if strings.Contains(msgs[i].Get("content").Raw, "image_url") {
			t.Fatalf("tool message %d still has an image: %s", i, msgs[i].Raw)
		}
	}
	if msgs[2].Get("content.0.text").String() != "Read image A" {
		t.Fatalf("tool text must stay: %s", msgs[2].Raw)
	}
	relay := msgs[4].Get("content").Array()
	if len(relay) != 3 || relay[1].Get("image_url.url").String() != "data:image/png;base64,AAAA" || relay[2].Get("image_url.url").String() != "data:image/png;base64,BBBB" {
		t.Fatalf("relayed images wrong: %s", msgs[4].Raw)
	}
}
