package handlers

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestFilterUpstreamHeaders_RemovesConnectionScopedHeaders(t *testing.T) {
	src := http.Header{}
	src.Add("Connection", "keep-alive, x-hop-a, x-hop-b")
	src.Add("Connection", "x-hop-c")
	src.Set("Keep-Alive", "timeout=5")
	src.Set("X-Hop-A", "a")
	src.Set("X-Hop-B", "b")
	src.Set("X-Hop-C", "c")
	src.Set("X-Request-Id", "req-1")
	src.Set("Set-Cookie", "session=secret")
	src.Set("x-cpa-trace-id", "upstream-trace")
	src.Set("Access-Control-Expose-Headers", "upstream-header")

	filtered := FilterUpstreamHeaders(src)
	if filtered == nil {
		t.Fatalf("expected filtered headers, got nil")
	}

	requestID := filtered.Get("X-Request-Id")
	if requestID != "req-1" {
		t.Fatalf("expected X-Request-Id to be preserved, got %q", requestID)
	}

	blockedHeaderKeys := []string{
		"Connection",
		"Keep-Alive",
		"X-Hop-A",
		"X-Hop-B",
		"X-Hop-C",
		"Set-Cookie",
		"x-cpa-trace-id",
		"Access-Control-Expose-Headers",
	}
	for _, key := range blockedHeaderKeys {
		value := filtered.Get(key)
		if value != "" {
			t.Fatalf("expected %s to be removed, got %q", key, value)
		}
	}
}

func TestFilterUpstreamHeaders_ReturnsNilWhenAllHeadersBlocked(t *testing.T) {
	src := http.Header{}
	src.Add("Connection", "x-hop-a")
	src.Set("X-Hop-A", "a")
	src.Set("Set-Cookie", "session=secret")

	filtered := FilterUpstreamHeaders(src)
	if filtered != nil {
		t.Fatalf("expected nil when all headers are filtered, got %#v", filtered)
	}
}

func TestFilterLocalResponseHeaders(t *testing.T) {
	src := http.Header{
		"X-CLIProxy-Response-State":       []string{"previous"},
		"X-CLIProxy-Previous-Response-ID": []string{"resp-1"},
		"X-Upstream-Other":                []string{"hidden"},
	}
	got := filterLocalResponseHeaders(src)
	if got.Get("X-CLIProxy-Response-State") != "previous" {
		t.Fatalf("response state = %q", got.Get("X-CLIProxy-Response-State"))
	}
	if got.Get("X-CLIProxy-Previous-Response-ID") != "resp-1" {
		t.Fatalf("previous response ID = %q", got.Get("X-CLIProxy-Previous-Response-ID"))
	}
	if got.Get("X-Upstream-Other") != "" {
		t.Fatalf("unexpected upstream header: %v", got)
	}
}

func TestDownstreamHeadersAfterInterceptorsPreservesLocalHeaders(t *testing.T) {
	base := http.Header{
		"X-CLIProxy-Response-State":       []string{"previous"},
		"X-CLIProxy-Previous-Response-ID": []string{"resp-1"},
	}
	got := downstreamHeadersAfterInterceptors(base, base.Clone(), false)
	if got.Get("X-CLIProxy-Response-State") != "previous" {
		t.Fatalf("response state = %q", got.Get("X-CLIProxy-Response-State"))
	}
	if got.Get("X-CLIProxy-Previous-Response-ID") != "resp-1" {
		t.Fatalf("previous response ID = %q", got.Get("X-CLIProxy-Previous-Response-ID"))
	}
}

func TestReasoningIncludedHeaderForwardedOnlyWhenUpstreamSentIt(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, sent := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/sent=%t", stream, sent), func(t *testing.T) {
				upstream := http.Header{"X-Upstream-Other": []string{"hidden"}}
				if sent {
					upstream.Set("x-reasoning-included", "true")
				}
				executor := &interceptorCaptureExecutor{
					execute: func(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
						return coreexecutor.Response{Payload: []byte(`{}`), Headers: upstream}, nil
					},
					stream: func(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (*coreexecutor.StreamResult, error) {
						chunks := make(chan coreexecutor.StreamChunk, 1)
						chunks <- coreexecutor.StreamChunk{Payload: []byte("payload")}
						close(chunks)
						return &coreexecutor.StreamResult{Headers: upstream, Chunks: chunks}, nil
					},
				}
				model := fmt.Sprintf("reasoning-included-%t-%t", stream, sent)
				handler := newInterceptorHandler(t, model, executor, &sdkconfig.SDKConfig{})
				body := []byte(fmt.Sprintf(`{"model":%q}`, model))

				var got http.Header
				if stream {
					data, headers, errs := handler.ExecuteStreamWithAuthManager(context.Background(), "openai-response", model, body, "")
					for range data {
					}
					for msg := range errs {
						if msg != nil {
							t.Fatalf("unexpected stream error: %+v", msg)
						}
					}
					got = headers
				} else {
					_, headers, msg := handler.ExecuteWithAuthManager(context.Background(), "openai-response", model, body, "")
					if msg != nil {
						t.Fatalf("unexpected error: %+v", msg)
					}
					got = headers
				}

				want := ""
				if sent {
					want = "true"
				}
				if value := got.Get("X-Reasoning-Included"); value != want {
					t.Fatalf("X-Reasoning-Included = %q, want %q", value, want)
				}
				if value := got.Get("X-Upstream-Other"); value != "" {
					t.Fatalf("X-Upstream-Other leaked: %q", value)
				}
			})
		}
	}
}
