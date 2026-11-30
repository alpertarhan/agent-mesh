import test from "node:test";
import assert from "node:assert/strict";
import { isQuiet, needsYou, secondLine, type Session } from "../src/model.ts";

const live = (over: Partial<Session>): Session => ({ id: "a", live: true, queued: 0, presence: {}, activity: "busy", ...over });

test("a waiting agent says what it waits for on the second line, in amber", () => {
	const s = live({ activity: "waiting", presence: { waiting_for: "permission" }, task: { summary: "Refactor the board" } });
	assert.deepEqual(secondLine(s)?.text, "permission");
	assert.equal(secondLine(s)?.amber, true);
});

test("waiting without a reason, or a reason while busy, shows the task as before", () => {
	assert.deepEqual(secondLine(live({ activity: "waiting", task: { summary: "Refactor" } })), {
		text: "Refactor",
		amber: false,
		title: "Refactor (agm task)",
	});
	assert.equal(secondLine(live({ presence: { waiting_for: "prompt" }, task: { summary: "Refactor" } }))?.text, "Refactor");
	assert.equal(secondLine(live({ activity: "waiting" })), null);
});

test("a blocked task keeps its reason, even while the agent waits", () => {
	const s = live({ activity: "waiting", presence: { waiting_for: "prompt" }, task: { summary: "Ship", state: "blocked", waiting_for: "review" } });
	assert.equal(secondLine(s)?.text, "blocked · review");
	assert.equal(secondLine(live({ task: { summary: "Ship", state: "blocked" } }))?.text, "blocked · Ship");
});

test("a waiting housing needs the user; one that does not report cannot say so", () => {
	assert.equal(needsYou(live({ activity: "waiting" })), true);
	assert.equal(needsYou(live({ task: { summary: "x", state: "blocked" } })), true);
	assert.equal(needsYou(live({ activity: "busy" })), false);
	assert.equal(needsYou(live({ activity: "waiting", presence: undefined })), false);
	assert.equal(needsYou(live({ activity: "waiting", stale: true })), false);
});

test("an agent idle with a task for twenty minutes gets the clock; one that is busy, waiting, stale, taskless or fresh does not", () => {
	const now = Date.parse("2026-11-30T12:00:00Z");
	const idle = (minutes: number, over: Partial<Session> = {}) =>
		live({ activity: "idle", task: { summary: "Write the notes" }, state_since: new Date(now - minutes * 60_000).toISOString(), ...over });
	assert.equal(isQuiet(idle(20), now), true);
	assert.equal(isQuiet(idle(19), now), false);
	assert.equal(isQuiet(idle(40, { activity: "busy" }), now), false);
	assert.equal(isQuiet(idle(40, { activity: "waiting" }), now), false);
	assert.equal(isQuiet(idle(40, { task: undefined }), now), false);
	assert.equal(isQuiet(idle(40, { stale: true }), now), false);
	assert.equal(isQuiet(live({ activity: "idle", task: { summary: "Write the notes" } }), now), false);
});
