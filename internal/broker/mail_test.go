package broker

import "testing"

func TestMailMode(t *testing.T) {
	for _, c := range []struct {
		harness string
		want    string
	}{
		{"pi", "push"},
		{"claude", "push"},
		{"codex", "push"},
		{"crush", "prompt"},
		{"agy", "prompt"},
		{"droid", "prompt"},
		{"muse", "prompt"},
		{"grok", "inbox"},
		{"", ""},
		{"PI", ""},
	} {
		if got := MailMode(c.harness); got != c.want {
			t.Errorf("MailMode(%q) = %q, want %q", c.harness, got, c.want)
		}
	}
}
