package executor

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type copilotGeminiBodyRecorder struct{ size int }

func (r *copilotGeminiBodyRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	r.size = len(body)
	return &http.Response{
		StatusCode: http.StatusRequestEntityTooLarge,
		Header:     http.Header{"Content-Type": {"text/plain"}},
		Body:       io.NopCloser(strings.NewReader("Request Entity Too Large")),
		Request:    req,
	}, nil
}

// The body limit applies to Copilot's Gemini only, buffered and streaming.
func TestOpenAICompatExecutorFitsCopilotGeminiBody(t *testing.T) {
	const limit = 5 << 20
	img := image.NewNRGBA(image.Rect(0, 0, 500, 500))
	rand.New(rand.NewSource(1)).Read(img.Pix)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	var parts []any
	for total := 0; total <= limit; total += buf.Len() * 4 / 3 {
		parts = append(parts, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(buf.Bytes()),
		}})
	}

	for _, tc := range []struct {
		name, baseURL, model string
		fits                 bool
	}{
		{"copilot gemini", "https://api.githubcopilot.com", "gemini-4-neon", true},
		{"copilot other model", "https://api.githubcopilot.com", "gpt-4.1", false},
		{"other upstream", "https://example.com/v1", "gemini-4-neon", false},
	} {
		for _, stream := range []bool{false, true} {
			payload, err := json.Marshal(map[string]any{"model": tc.model, "max_tokens": 10, "stream": stream,
				"messages": []any{map[string]any{"role": "user", "content": parts}}})
			if err != nil {
				t.Fatal(err)
			}
			recorder := &copilotGeminiBodyRecorder{}
			ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(recorder))
			auth := &cliproxyauth.Auth{Provider: "openai-compatibility", Attributes: map[string]string{"base_url": tc.baseURL, "api_key": "test"}}
			req := cliproxyexecutor.Request{Model: tc.model, Payload: payload}
			opts := cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude, Stream: stream}
			executor := NewOpenAICompatExecutor("openai-compatibility", &config.Config{})
			if stream {
				_, _ = executor.ExecuteStream(ctx, auth, req, opts)
			} else {
				_, _ = executor.Execute(ctx, auth, req, opts)
			}
			if recorder.size == 0 || (recorder.size <= limit) != tc.fits {
				t.Errorf("%s, stream=%v: sent %d bytes, want under the limit = %v", tc.name, stream, recorder.size, tc.fits)
			}
		}
	}
}
