package openai

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestResponsesWebsocketHandshakeReasoningIncluded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, tc := range map[string]struct {
		baseURL, websockets, want string
	}{
		"copilot":                    {"https://api.githubcopilot.com", "true", "true"},
		"copilot without websockets": {"https://api.githubcopilot.com", "false", ""},
		"other upstream":             {"https://example.com/githubcopilot.com", "true", ""},
	} {
		t.Run(name, func(t *testing.T) {
			manager := coreauth.NewManager(nil, nil, nil)
			if _, err := manager.Register(context.Background(), &coreauth.Auth{
				ID: "a", Provider: "codex", Status: coreauth.StatusActive,
				Attributes: map[string]string{"base_url": tc.baseURL, "websockets": tc.websockets},
			}); err != nil {
				t.Fatal(err)
			}
			h := NewOpenAIResponsesAPIHandler(handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager))
			router := gin.New()
			router.GET("/v1/responses", h.ResponsesWebsocket)
			server := httptest.NewServer(router)
			defer server.Close()
			conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if got := resp.Header.Get("X-Reasoning-Included"); got != tc.want {
				t.Fatalf("X-Reasoning-Included = %q, want %q", got, tc.want)
			}
		})
	}
}
