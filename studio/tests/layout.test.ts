import test from "node:test";
import assert from "node:assert/strict";
import {
	HANG_MS,
	LEAVE_MS,
	FLY_MS,
	kindOf,
	leadOf,
	leads,
	sections,
	shelfWidth,
	shelves,
	perShelf,
	sizeOf,
	notes,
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

test("every agent with reports leads a crew, its plain reports follow, and the rest close the line", () => {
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

test("shelves fill from the left and never split a crew unless it is alone too wide", () => {
	const g = (lead: string, n: number): Section => ({ lead, members: Array.from({ length: n }, (_, i) => s(lead + i)) });
	assert.equal(perShelf(1392), 14);
	// 1340 px of figures.
	assert.equal(shelfWidth(14, 1), 1340);
	assert.equal(shelfWidth(3, 1, 1), 348);
	// 1392 px holds fourteen figures in one crew, or in two: seven and seven fit side by side.
	assert.deepEqual(shelves([g("a", 7), g("b", 7)], 1392).map((r) => r.map((x) => x.members.length)), [[7, 7]]);
	// Two crews of seven need the room between them too: 1330 px does not hold both.
	assert.deepEqual(shelves([g("a", 7), g("b", 7)], 1330).map((r) => r.map((x) => x.lead)), [["a"], ["b"]]);
	// A shelf that cannot hold two crews takes one at a time.
	assert.deepEqual(shelves([g("a", 5), g("b", 5)], 900).map((r) => r.map((x) => x.lead)), [["a"], ["b"]]);
	// Alone too wide, a crew is cut to size, nobody twice, and its lead stands only on the first piece.
	const cut = shelves([g("a", 5)], 320);
	assert.deepEqual(cut.map((r) => r.map((x) => [x.lead, x.tail ?? false, x.members.length])), [[["a", false, 3]], [["a", true, 2]]]);
	assert.deepEqual(cut.flatMap((r) => r.flatMap((x) => x.members.map((m) => m.id))), ["a0", "a1", "a2", "a3", "a4"]);
});


test("named crews stand in the order the list first names them, by name within", () => {
	const list = [s("cy", { name: "Cy", harness: "claude" }), s("bob", { name: "Bob", harness: "pi" }), s("amy", { name: "Amy", harness: "pi" })];
	assert.deepEqual(sections(list, (x) => x.harness).map((g) => [g.lead, g.caption, g.members.map((m) => m.id)]), [[undefined, "claude", ["cy"]], [undefined, "pi", ["amy", "bob"]]]);
});

test("a named crew is cut narrower, since its caption takes the place of part of a figure, and keeps its name on every piece", () => {
	const crew: Section = { caption: "Busy", members: [s("a"), s("b"), s("c")] };
	assert.deepEqual(shelves([crew], 330).map((r) => r.map((x) => [x.caption, x.tail ?? false, x.members.length])), [[["Busy", false, 2]], [["Busy", true, 1]]]);
	assert.ok(shelfWidth(2, 1, 1) <= 330);
	// A named crew that fits whole is one piece.
	assert.deepEqual(shelves([crew], 1392).map((r) => r.map((x) => x.members.length)), [[3]]);
});

test("a folded crew takes the place of its one figure and the count beside it", () => {
	assert.equal(sizeOf({ members: [s("a")], fold: 3 }), 2);
	const folded: Section = { lead: "a", members: [s("a")], fold: 3 };
	assert.deepEqual(shelves([folded, { members: [s("x")] }], 300).map((r) => r.map((x) => x.members.map((m) => m.id))), [[["a"]], [["x"]]]);
	assert.deepEqual(shelves([folded, { members: [s("x")] }], 1392).map((r) => r.map((x) => x.members.map((m) => m.id))), [[["a"], ["x"]]]);
});
test("a note flies, hangs and leaves by the age of its row; reduced motion starts it where it lands", () => {
	const live = [msg("new", 200), msg("hung", FLY_MS + 5), msg("old", FLY_MS + HANG_MS + 10), msg("gone", FLY_MS + HANG_MS + LEAVE_MS), msg("ask", FLY_MS - 1, { expects_reply: true })];
	const all = notes(live, T0, FLY_MS);
	// Oldest first, so the oldest keeps its place and the newest lands on top.
	const shape = all.map((t) => [t.id, t.state, t.kind]);
	assert.deepEqual(shape, [
		["old", "leaving", "send"],
		["hung", "hanging", "send"],
		["ask", "flying", "ask"],
		["new", "flying", "send"],
	]);
	assert.deepEqual(notes([...live].reverse(), T0, FLY_MS).map((t) => t.id), all.map((t) => t.id));
	assert.deepEqual(notes([msg("new", 0)], T0, 0).map((t) => t.state), ["hanging"]);
	assert.equal(kindOf({ reply_to: "x" }), "reply");
	assert.equal(kindOf({ expects_reply: true }), "ask");
	assert.equal(toMs("2026-11-30T10:00:00Z"), T0);
	assert.equal(toMs(""), 0);
	assert.deepEqual([waited(48_200), waited(245_000), waited(5_100_000)], ["48s", "4m", "1h 25m"]);
});
