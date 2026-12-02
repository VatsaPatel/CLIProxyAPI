package helps

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
)

// Shapes taken from real tools (mcp__workiq__retrieve, Claude Code ArtifactData) that Copilot's
// Gemini rejected with 400; after normalization they must match the accepted forms.
func TestNormalizeCopilotGeminiToolSchemas(t *testing.T) {
	doc := ojson.NewDocString(`{"tools":[{"type":"function","function":{"name":"retrieve","parameters":{"type":"object","properties":{
		"capabilities":{"type":["array","null"],"default":null,"items":{"type":["object","null"],"required":["name"],"anyOf":[
			{"properties":{"name":{"const":"People"}}},
			{"properties":{"name":{"const":"Email"},"folders":{"type":["array","null"],"items":{"type":"object","properties":{"folder_id":{"type":"string"}},"required":["folder_id"]}}}}
		]}},
		"where":{"type":"array","items":{"type":"array","prefixItems":[{"type":"string"},{}]}},
		"mode":{"type":"string","enum":["a","b"],"default":"a"}
	}}}}]}`)
	NormalizeCopilotGeminiToolSchemasDoc(doc)
	params := doc.Get("tools.0.function.parameters")

	items := params.Get("properties.capabilities.items")
	if items.Get("type").Exists() || items.Get("required").Exists() {
		t.Fatalf("anyOf node must drop sibling type and undeclared required: %s", items.Raw)
	}
	if got := items.Get("anyOf.0.type").String(); got != "object" {
		t.Fatalf("untyped anyOf branch type = %q, want object", got)
	}
	if got := items.Get("anyOf.1.properties.folders.items.required.0").String(); got != "folder_id" {
		t.Fatalf("declared required must stay, got %s", items.Get("anyOf.1.properties.folders.items").Raw)
	}
	if got := params.Get("properties.where.items.items").Raw; got != "{}" {
		t.Fatalf("array without items must get items {}, got %q", got)
	}
	mode := params.Get("properties.mode")
	if mode.Get("type").String() != "string" || mode.Get("enum.#").Int() != 2 || mode.Get("default").String() != "a" || len(mode.Map()) != 3 {
		t.Fatalf("schemas without these shapes must keep their meaning, got %s", mode.Raw)
	}
}
