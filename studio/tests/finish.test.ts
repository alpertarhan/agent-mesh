import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { HARNESSES, harnessKey } from "../src/board/finish.ts";

const css = readFileSync(new URL("../src/style.css", import.meta.url), "utf8");
const badges = readFileSync(new URL("../src/board/Badges.tsx", import.meta.url), "utf8");
const hasBadge = (k: string) =>
	[".svg", ".png"].some((ext) => existsSync(new URL(`../src/board/badges/${k}${ext}`, import.meta.url)) && badges.includes(`./badges/${k}${ext}`));
const hasFinish = (k: string) => css.includes(`.agent[data-harness="${k}"]`);

test("every known harness resolves to a badge and a finish", () => {
	assert.equal(HARNESSES.length, 11);
	assert.equal(harnessKey("claude-code"), "claude");
	for (const h of ["pi", "omp", "claude", "codex", "muse", "droid", "opencode", "crush", "agy", "grok", "shell"]) {
		assert.equal(harnessKey(h), h);
		assert.ok(hasBadge(h), `badge for ${h}`);
		assert.ok(hasFinish(h), `finish for ${h}`);
	}
});

test("an unknown harness falls back to the bare badge and finish", () => {
	for (const h of [undefined, "", "emacs"]) {
		assert.equal(harnessKey(h), "unknown");
	}
	assert.ok(hasBadge("unknown") && hasFinish("unknown"));
});
