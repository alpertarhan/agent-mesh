package broker

// MailMode is how a harness takes in mail, as its adapter documents it (docs/integrations.md). It is documented
// harness behaviour, not a receipt and not evidence about any one message:
//   - "push": the daemon delivers into the running session and wakes an idle one (pi, omp, opencode,
//     Claude Code, Codex);
//   - "prompt": mail comes in at the next prompt or tool call, and nothing wakes it when idle
//     (crush, agy, Droid, Muse);
//   - "inbox": nothing is pushed; the agent reads it when it runs agm inbox (Grok Build).
//
// An unknown harness is "".
func MailMode(harness string) string {
	switch harness {
	case "pi", "omp", "opencode", "claude", "codex":
		return "push"
	case "crush", "agy", "droid", "muse":
		return "prompt"
	case "grok":
		return "inbox"
	}
	return ""
}
