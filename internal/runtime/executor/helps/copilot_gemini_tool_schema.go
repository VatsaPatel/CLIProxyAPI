package helps

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
)

// GitHub Copilot's Gemini models reject some valid JSON Schema shapes in tool parameters with a
// bare "400 invalid request body", and a Claude Code session fails on every turn once such a tool
// is loaded (for example an MCP tool fetched through ToolSearch). Each rule below was isolated
// against Copilot (gemini-4-neon, 2026-12-02):
//   - "type" next to "anyOf"/"oneOf" on the same node
//   - an "anyOf"/"oneOf" branch without "type"
//   - "required" naming a property that is not declared in the sibling "properties"
//   - an array schema without "items"
// The fixes only drop or add those keywords, so every argument the original schema accepted is
// still accepted.

// IsCopilotGeminiTarget reports whether a request goes to a Gemini model on GitHub Copilot.
func IsCopilotGeminiTarget(baseURL, model string) bool {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gemini") {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "githubcopilot.com" || strings.HasSuffix(host, ".githubcopilot.com")
}

// NormalizeCopilotGeminiToolSchemasDoc rewrites Chat tool parameter schemas in place.
func NormalizeCopilotGeminiToolSchemasDoc(doc *ojson.Doc) {
	for i, tool := range doc.Get("tools").Array() {
		params := tool.Get("function.parameters")
		if !params.IsObject() {
			continue
		}
		var schema any
		if err := json.Unmarshal([]byte(params.Raw), &schema); err != nil {
			continue
		}
		if !normalizeCopilotGeminiSchema(schema) {
			continue
		}
		out, err := json.Marshal(schema)
		if err != nil {
			continue
		}
		_ = doc.SetRaw("tools."+strconv.Itoa(i)+".function.parameters", string(out))
	}
}

// normalizeCopilotGeminiSchema walks schema nodes only (never enum/const/default values) and
// reports whether anything changed.
func normalizeCopilotGeminiSchema(node any) bool {
	m, ok := node.(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for _, key := range []string{"properties", "$defs", "definitions", "patternProperties"} {
		if children, ok := m[key].(map[string]any); ok {
			for _, child := range children {
				changed = normalizeCopilotGeminiSchema(child) || changed
			}
		}
	}
	for _, key := range []string{"items", "additionalProperties", "not", "contains", "propertyNames"} {
		changed = normalizeCopilotGeminiSchema(m[key]) || changed
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf", "prefixItems"} {
		if list, ok := m[key].([]any); ok {
			for _, child := range list {
				changed = normalizeCopilotGeminiSchema(child) || changed
			}
		}
	}

	for _, key := range []string{"anyOf", "oneOf"} {
		branches, ok := m[key].([]any)
		if !ok {
			continue
		}
		if _, hasType := m["type"]; hasType {
			delete(m, "type")
			changed = true
		}
		for _, b := range branches {
			branch, ok := b.(map[string]any)
			if !ok || branch["type"] != nil || hasSchemaComposition(branch) {
				continue
			}
			branch["type"] = inferSchemaType(branch)
			changed = true
		}
	}

	if required, ok := m["required"].([]any); ok {
		props, _ := m["properties"].(map[string]any)
		kept := required[:0:0]
		for _, r := range required {
			if name, ok := r.(string); ok && props != nil && props[name] != nil {
				kept = append(kept, r)
			}
		}
		if len(kept) != len(required) {
			changed = true
			if len(kept) == 0 {
				delete(m, "required")
			} else {
				m["required"] = kept
			}
		}
	}

	if schemaTypeIncludes(m["type"], "array") && m["items"] == nil {
		m["items"] = map[string]any{}
		changed = true
	}
	return changed
}

func hasSchemaComposition(m map[string]any) bool {
	for _, key := range []string{"anyOf", "oneOf", "allOf", "$ref"} {
		if m[key] != nil {
			return true
		}
	}
	return false
}

func inferSchemaType(m map[string]any) string {
	if m["properties"] != nil || m["required"] != nil || m["additionalProperties"] != nil {
		return "object"
	}
	if m["items"] != nil || m["prefixItems"] != nil {
		return "array"
	}
	value, ok := m["const"]
	if !ok {
		if enum, isList := m["enum"].([]any); isList && len(enum) > 0 {
			value, ok = enum[0], true
		}
	}
	if ok {
		switch v := value.(type) {
		case bool:
			return "boolean"
		case string:
			return "string"
		case float64:
			if v == float64(int64(v)) {
				return "integer"
			}
			return "number"
		case int, int64:
			return "integer"
		}
	}
	return "object"
}

func schemaTypeIncludes(t any, want string) bool {
	switch v := t.(type) {
	case string:
		return v == want
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}
