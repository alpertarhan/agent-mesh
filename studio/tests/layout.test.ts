import test from "node:test";
import assert from "node:assert/strict";
import {
	HANG_MS,
	LEAVE_MS,
	AIR,
	back,
	flight,
	CATCH_MS,

	kindOf,
	leadOf,
	leads,
	sections,
	trees,
	shelfWidth,
	shelves,
	perShelf,
	sizeOf,
	nextChange,
	notes,
	place,
	toMs,
	waited,
	type LayoutSession,
	type Section,
	type Box,
	type Frame,
	type LayoutTraffic,
	type Note,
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
test("a note winds up, flies, is carried, hangs and leaves by the age of its row; reduced motion starts it where it lands", () => {
	const [WIND_MS, FLY_MS] = AIR.send,
		R = WIND_MS + FLY_MS + CATCH_MS,
		live = [
			msg("new", WIND_MS - 20),
			msg("air", WIND_MS + 5),
			msg("hand", R - 5),
			msg("hung", R + 10),
			msg("old", R + HANG_MS + 10),
			msg("gone", R + HANG_MS + LEAVE_MS),
			msg("ask", R - 15, { expects_reply: true }),
		];
	const all = notes(live, T0, true);
	// Oldest first, so the oldest keeps its place and the newest lands on top.
	const shape = all.map((t) => [t.id, t.state, t.kind]);
	assert.deepEqual(shape, [
		["old", "leaving", "send"],
		["hung", "hanging", "send"],
		["hand", "catching", "send"],
		// Still in the air at an age when a send is caught: an ask is lobbed slowly and floats longer.
		["ask", "flying", "ask"],
		["air", "flying", "send"],
		["new", "winding", "send"],
	]);
	assert.deepEqual(notes([...live].reverse(), T0, true).map((t) => t.id), all.map((t) => t.id));
	assert.deepEqual(notes([msg("new", 0)], T0, false).map((t) => [t.state, t.wind, t.air]), [["hanging", 0, 0]]);
	// When the next change of state is due, for the clock to wake on it.
	assert.deepEqual([0, WIND_MS, R, R + HANG_MS, R + HANG_MS + LEAVE_MS].map((age) => nextChange(age, "send", true)), [WIND_MS, WIND_MS + FLY_MS, R + HANG_MS, R + HANG_MS + LEAVE_MS, Infinity]);
	assert.equal(nextChange(0, "send", false), HANG_MS);
	assert.equal(kindOf({ reply_to: "x" }), "reply");
	assert.equal(kindOf({ expects_reply: true }), "ask");
	assert.equal(toMs("2026-11-30T10:00:00Z"), T0);
	assert.equal(toMs(""), 0);
	assert.deepEqual([waited(48_200), waited(245_000), waited(5_100_000)], ["48s", "4m", "1h 25m"]);
});

test("an ask is lobbed slowly; a reply is a flick that comes back along the way its ask went", () => {
	const lob = notes([msg("q", 1, { expects_reply: true })], T0, true)[0]!,
		flick = notes([msg("a", 1, { reply_to: "q" })], T0, true)[0]!;
	assert.deepEqual([lob.wind, lob.air, flick.wind, flick.air, flick.replyTo], [420, 1500, 120, 900, "q"]);
	assert.deepEqual([nextChange(300, "send", true), nextChange(300, "reply", true)], [220 + 1150, 120 + 900]);
	// Highest and most unsteady is the ask, lowest and steadiest the reply.
	const p0: [number, number] = [100, 300],
		p2: [number, number] = [500, 300];
	const top = (f: Frame[]) => Math.min(...f.map((p) => p.y)),
		swing = (f: Frame[]) => Math.max(...f.map((p) => p.r)) - Math.min(...f.map((p) => p.r));
	const ask = flight(p0, p2, "ask"),
		send = flight(p0, p2, "send"),
		reply = flight(p0, p2, "reply");
	assert.ok(top(ask) < top(send) && top(send) < top(reply), [top(ask), top(send), top(reply)].join(" "));
	assert.ok(swing(ask) > swing(send) && swing(send) > swing(reply), [swing(ask), swing(send), swing(reply)].join(" "));
	// The way back starts where the ask ended and ends where it began, unless the one who answers is elsewhere now.
	const again = back(ask, [p2[0], p2[1]])!;
	assert.deepEqual([again[0]!.x, again.at(-1)!.x, again[0]!.at, again.at(-1)!.at], [p2[0], p0[0], 0, 1]);
	assert.equal(back(ask, [p2[0] + 40, p2[1]]), null);
});

test("notes pile up under their figure, newest on top; one under a neighbour's newer note is put away where it hangs", () => {
	const box = (x: number): Box => ({ x, w: 100, head: 50, foot: 110, under: 110, shelf: 0 }),
		boxes = new Map([["a", box(40)], ["b", box(160)], ["far", box(900)]]),
		at = (id: string, to: string, age: number, state: Note["state"] = "hanging", extra: Partial<Note> = {}): Note => ({ id, from: "far", to, kind: "send", state, age, wind: 0, air: 0, ...extra });
	// Listed oldest first; the newest sits highest and two older ones show an edge below it.
	const p = place([at("1", "a", 900), at("2", "a", 800), at("3", "a", 700), at("4", "a", 600)], boxes, 1000);
	assert.deepEqual(["4", "3", "2", "1"].map((id) => p.get(id)!.end[1]), [116, 122, 128, 128]);
	assert.equal(p.get("1")!.w, 260);
	// b stands within a note's width of a: its newer note wins and a's stays where it hung, out of sight.
	const q = place([at("1", "a", 900), at("2", "b", 800)], boxes, 1000);
	assert.equal(q.get("2")!.gone, undefined);
	assert.deepEqual([q.get("1")!.gone, q.get("1")!.end[1]], [true, 116]);
	// A note in flight has its path: seventeen points from one hand to the other.
	const f = place([at("5", "far", 10, "flying")], boxes, 1000).get("5")!.frames!;
	assert.deepEqual([f.length, f[0]!.at, f.at(-1)!.at], [17, 0, 1]);
	});
	
	test("mail to a figure nothing wakes is not caught: it drops under the nameplate, with nothing to carry", () => {
		const box = (x: number): Box => ({ x, w: 100, head: 50, foot: 110, under: 110, shelf: 0 }),
			boxes = new Map([["a", box(40)], ["b", box(160)]]),
			note = (state: Note["state"]): Note => ({ id: "5", from: "a", to: "b", kind: "send", state, age: 10, wind: 220, air: 1150 });
		const caught = place([note("flying")], boxes, 1000).get("5")!,
			dropped = place([note("flying")], boxes, 1000, new Map(), new Set(["b"])).get("5")!;
		// Awake, the plane ends in b's left hand and the note is carried down from there.
		assert.deepEqual([caught.slot, Math.round(caught.frames!.at(-1)!.x), caught.frames!.at(-1)!.y, !!caught.carry], [undefined, 190, 70, true]);
		// Asleep, it ends where the note hangs, eight points under the nameplate, and nothing carries it.
		const last = dropped.frames!.at(-1)!;
			assert.deepEqual([dropped.slot, dropped.carry, last.at, last.x, last.y], [true, null, 1, 210, 124]);
});

test("the Tree arrangement keeps a family on one plank, depth first: a lead, each report, and under it its own", () => {
	const list = [
		s("cy", { name: "Cy", parent: "bob" }),
		s("bob", { name: "Bob", parent: "lead" }),
		s("amy", { name: "Amy", parent: "lead" }),
		s("lead", { name: "Lead" }),
		s("zoe", { name: "Zoe" }),
		s("al", { name: "Al" }),
		s("mia", { name: "Mia", reports_to: "amy" }),
	];
	assert.deepEqual(
		trees(list).map((g) => [g.lead, g.members.map((m) => m.id)]),
		[["lead", ["lead", "amy", "mia", "bob", "cy"]], [undefined, ["al", "zoe"]]],
	);
	// A lead that left the mesh: what hung under its report stands behind that report.
	assert.deepEqual(trees([list[0]!, list[1]!]).map((g) => [g.lead, g.members.map((m) => m.id)]), [["bob", ["bob", "cy"]]]);
});
