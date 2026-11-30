import test from "node:test";
import assert from "node:assert/strict";
import {
	HANG_MS,
	LEAVE_MS,
	RIDE_MS,
	kindOf,
	leadOf,
	leads,
	perRail,
	railWidth,
	rails,
	sections,
	tickets,
	toMs,
	waited,
	type LayoutSession,
	type Section,
	type LayoutTraffic,
} from "../src/layout.ts";

const s = (id: string, extra: Partial<LayoutSession> = {}): LayoutSession => ({ id, ...extra });
const at = (ms: number) => new Date(ms).toISOString();
const T0 = Date.parse("2026-11-30T10:00:00Z");
const msg = (id: string, age: number, extra: Partial<LayoutTraffic> = {}): LayoutTraffic => ({ id, from: "a", to: "b", at: at(T0 - age), ...extra });

test("a session's lead is its reports_to, else its spawning parent, else nobody", () => {
	const ids = new Set(["a", "b", "c"]);
	assert.equal(leadOf(s("b", { reports_to: "a", parent: "c" }), ids), "a");
	assert.equal(leadOf(s("b", { reports_to: "gone", parent: "c" }), ids), "c");
	assert.equal(leadOf(s("b", { reports_to: "b" }), ids), undefined);
	assert.equal(leadOf(s("b"), ids), undefined);
	assert.deepEqual([...leads([s("a"), s("b", { reports_to: "a" })])], [["b", "a"]]);
});

test("every agent with reports leads a group, its plain reports follow, and the rest close the line", () => {
	const got = sections([
		s("w", { name: "zeta", parent: "lead" }),
		s("solo-b", { name: "Y" }),
		s("lead", { name: "Lead" }),
		s("mid", { name: "Mid", reports_to: "lead" }),
		s("kid", { name: "kid", reports_to: "mid" }),
		s("solo-a", { name: "x" }),
	]);
	assert.deepEqual(
		got.map((g: Section) => [g.lead, g.members.map((m) => m.id)]),
		[
			["lead", ["lead", "w"]],
			["mid", ["mid", "kid"]],
			[undefined, ["solo-a", "solo-b"]],
		],
	);
	// A parent cycle makes two leads of each other and loses nobody.
	assert.deepEqual(sections([s("x", { parent: "y" }), s("y", { parent: "x" })]).map((g) => [g.lead, g.members.length]), [["x", 1], ["y", 1]]);
});

test("rails fill from the left and never split a group unless it is alone too wide", () => {
	const g = (lead: string, n: number): Section => ({ lead, members: Array.from({ length: n }, (_, i) => s(lead + i)) });
	assert.equal(perRail(1392), 9);
	assert.equal(railWidth(9, 1), 1264);
	// 1392 px holds nine labels in one group, or seven in two: four and three fit side by side.
	assert.deepEqual(rails([g("a", 4), g("b", 3), g("c", 4)], 1392).map((r) => r.map((x) => x.members.length)), [[4, 3], [4]]);
	// A rail that cannot hold two groups takes one at a time.
	assert.deepEqual(rails([g("a", 5), g("b", 5)], 1000).map((r) => r.map((x) => x.lead)), [["a"], ["b"]]);
	// Alone too wide, a group is cut to size with its lead on the first piece.
	assert.deepEqual(rails([g("a", 5)], 320).map((r) => r.map((x) => [x.lead, x.members.length])), [[["a", 2]], [[undefined, 2]], [[undefined, 1]]]);
});

test("a ticket rides, hangs and leaves by the age of its row; reduced motion starts it where it lands", () => {
	const live = [msg("new", 200), msg("hung", RIDE_MS + 5), msg("old", RIDE_MS + HANG_MS + 10), msg("gone", RIDE_MS + HANG_MS + LEAVE_MS), msg("ask", RIDE_MS - 1, { expects_reply: true })];
	const all = tickets(live, T0, RIDE_MS);
	// Oldest first, so the oldest keeps its place and the newest lands on top.
	const shape = all.map((t) => [t.id, t.state, t.kind]);
	assert.deepEqual(shape, [
		["old", "leaving", "send"],
		["hung", "hanging", "send"],
		["ask", "riding", "ask"],
		["new", "riding", "send"],
	]);
	assert.deepEqual(tickets([...live].reverse(), T0, RIDE_MS).map((t) => t.id), all.map((t) => t.id));
	assert.deepEqual(tickets([msg("new", 0)], T0, 0).map((t) => t.state), ["hanging"]);
	assert.equal(kindOf({ reply_to: "x" }), "reply");
	assert.equal(kindOf({ expects_reply: true }), "ask");
	assert.equal(toMs("2026-11-30T10:00:00Z"), T0);
	assert.equal(toMs(""), 0);
	assert.deepEqual([waited(48_200), waited(245_000), waited(5_100_000)], ["48s", "4m", "1h 25m"]);
});
