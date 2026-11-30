package broker

import "testing"

func TestMailMode(t *testing.T) {
	for _, c := range []struct {
		harness string
		pane    bool
		want    string
	}{
		{"pi", false, "push"},
		{"claude", false, "push"},
		{"codex", false, "push"},
		{"crush", false, "prompt"},
		{"crush", true, "push"},
		{"agy", true, "push"},
		{"droid", true, "prompt"},
		{"muse", false, "prompt"},
		{"grok", true, "inbox"},
		{"", false, ""},
		{"PI", false, ""},
	} {
		if got := MailMode(c.harness, c.pane); got != c.want {
			t.Errorf("MailMode(%q, %t) = %q, want %q", c.harness, c.pane, got, c.want)
		}
	}
}
