package helps

import "testing"

func TestIsModelSubstitutedCopilotDots(t *testing.T) {
	for _, c := range []struct {
		req, srv string
		want     bool
	}{
		{"claude-opus-5.6", "claude-opus-5-6", false},
		{"claude-opus-5-6", "claude-opus-5.6", false},
		{"claude-opus-5.6", "claude-opus-5-5", true},
		{"claude-opus-5.6", "claude-sonnet-5-6", true},
		{"gpt-6.3-astra", "gpt-6.2-sol", true},
	} {
		if got := IsModelSubstituted(c.req, c.srv); got != c.want {
			t.Errorf("%s served as %s: got %v, want %v", c.req, c.srv, got, c.want)
		}
	}
}
