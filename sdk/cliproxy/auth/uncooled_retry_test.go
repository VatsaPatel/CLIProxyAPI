package auth

import (
	"context"
	"testing"
	"time"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestUncooled429RetriesBackOffPerRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		disableCooling bool
		attempt        int
		maxWait        time.Duration
		min, max       time.Duration
	}{
		"first retry":            {true, 0, 30 * time.Second, 500 * time.Millisecond, 1500 * time.Millisecond},
		"later retry":            {true, 5, 30 * time.Second, 4 * time.Second, 12 * time.Second},
		"capped by max interval": {true, 5, time.Second, time.Second, time.Second},
		"cooling on keeps floor": {false, 0, 30 * time.Second, 9 * time.Second, 10 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewManager(nil, nil, nil)
			auth := &Auth{ID: "uncooled-" + name, Provider: "codex", Status: StatusActive}
			m.SetConfig(&internalconfig.Config{DisableCooling: tc.disableCooling})
			if _, err := m.Register(context.Background(), auth); err != nil {
				t.Fatal(err)
			}
			err := &Error{HTTPStatus: 429, Message: "too many requests"}
			wait, ok := m.shouldRetryAfterErrorWithAttempted(context.Background(), cliproxyexecutor.Options{}, err,
				tc.attempt, []string{"codex"}, "", tc.maxWait, -1, 6, map[string]struct{}{auth.ID: {}})
			if !ok || wait < tc.min || wait > tc.max {
				t.Fatalf("wait = %v, retry = %v; want %v to %v", wait, ok, tc.min, tc.max)
			}
		})
	}
}
