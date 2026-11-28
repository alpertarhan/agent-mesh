/** Harnesses with a finish and a badge; anything else gets the bare ones ("unknown"). */
export const HARNESSES = ["pi","omp","claude","codex","muse","droid","opencode","crush","agy","grok","shell"] as const;
export type HarnessKey = (typeof HARNESSES)[number] | "unknown";

/** The finish and badge key for a session's harness name. */
export const harnessKey = (harness?: string): HarnessKey => {
	const h = harness?.trim().toLowerCase().replace(/^claude-code$/, "claude"); // the name Claude Code reports
	return (HARNESSES as readonly string[]).includes(h ?? "") ? (h as HarnessKey) : "unknown";
};
