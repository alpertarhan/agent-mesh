import test from "node:test";
import assert from "node:assert/strict";
import { HEAT_MS, claim, heatOf, isQuiet, needsYou, pruneFresh, readStringSet, recent, secondLine, shq, workOf, type Session, type Traffic } from "../src/model.ts";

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

test("mail of the last twenty seconds counts per receiver, oldest first, and sets the heat step", () => {
	const T0 = Date.parse("2026-11-30T10:00:00Z"),
		row = (id: string, to: string, age: number): Traffic => ({ id, from: "x", to, at: new Date(T0 - age).toISOString() }),
		rows = [row("1", "a", 1000), row("2", "a", 5000), row("3", "b", HEAT_MS - 1), row("4", "a", HEAT_MS), row("5", "a", -2000)];
	assert.deepEqual([...recent(rows, T0)], [
		["a", [T0 - 5000, T0 - 1000]],
		["b", [T0 - HEAT_MS + 1]],
	]);
	assert.deepEqual([0, 2, 5, 9].map(heatOf), [null, "glad", "buzzing", "fire"]);
});

test("shq single-quotes a shell id and escapes embedded single quotes", () => {
	assert.equal(shq("a'b$c"), "'a'\\''b$c'");
});

test("readStringSet takes only strings from an array and drops corrupt storage state", () => {
	assert.deepEqual(readStringSet('["a",1,null,"b"]'), new Set(["a", "b"]));
	assert.deepEqual(readStringSet("{bad"), new Set());
	assert.deepEqual(readStringSet("[1]"), new Set());
});

test("pruneFresh keeps only ids in the retained window", () => {
	const known = new Set(["old", "kept", "gone"]);
	pruneFresh(known, ["kept", "new"]);
	assert.deepEqual(new Set(known), new Set(["kept"]));
});

test("work linked to an ask is its taker's claim: found by the request id, named by the state it reports", () => {
	const worker = live({ id: "w", task: { summary: "Review auth", state: "working", request_id: "m1" } }),
		other = live({ task: { summary: "Unlinked", state: "done" } });
	assert.deepEqual(workOf([other, worker], "m1"), { by: "w", task: worker.task });
	assert.equal(workOf([other, worker], "m2"), null);
	assert.deepEqual(["accepted", "working", "blocked", "done", "x"].map(claim), ["Accepted", "Working", "Blocked", "Done, no reply", null]);
});
