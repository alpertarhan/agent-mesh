import test from "node:test";
import assert from "node:assert/strict";
import {
	arrange,
	cables,
	curve,
	exits,
	JACK,
	NODE_H,
	NODE_W,
	pairKey,
	pathD,
	pendingAsks,
	placeSleeve,
	port,
	PRESETS,
	route,
	type Preset,
	type Pt,
} from "../src/layout.ts";

const traffic = [
	{ id: "1", from: "a", to: "b", at: 1, expects_reply: true },
	{ id: "2", from: "b", to: "a", at: 2, reply_to: "1" },
	{ id: "3", from: "a", to: "x", at: 3 },
	{ id: "4", from: "a", to: "a", at: 4 },
];

test("one cable per pair, both directions counted, unknown agents left out", () => {
	const r = cables(traffic, new Set(["a", "b"]));
	assert.equal(r.length, 1);
	assert.equal(r[0]!.key, pairKey("b", "a"));
	assert.deepEqual(
		[r[0]!.a, r[0]!.asks, r[0]!.replies, r[0]!.sends],
		["a", 1, 1, 0],
	);
	assert.equal(r[0]!.recent[0]!.id, "2"); // newest first
	assert.deepEqual(
		r.map((c) => [c.key, c.asks, c.replies, c.sends]),
		cables([...traffic].reverse(), new Set(["b", "a"])).map((c) => [
			c.key,
			c.asks,
			c.replies,
			c.sends,
		]),
	);
});


const ids = (...s: string[]) => s.map((id) => ({ id }));
const link = (a: string, b: string) => ({ a, b });
const PS: Preset[] = ["flow", "teams", "harness"];
const sessions = [
	{ id: "hub", harness: "pi" },
	{ id: "a", parent: "hub", harness: "pi" },
	{ id: "b", parent: "hub", harness: "omp" },
	{ id: "c", parent: "hub" },
	{ id: "d", parent: "a" },
	{ id: "e" },
	{ id: "f", harness: "omp" },
];
const links = [link("hub", "a"), link("hub", "b"), link("hub", "c"), link("a", "d")];

test("presets are listed in toolbar order", () => {
	assert.deepEqual(PRESETS.map((p) => p.id), PS);
});

test("arrange ignores input order, in every preset", () => {
	for (const p of PS)
		assert.deepEqual(
			arrange(sessions, links, p),
			arrange([...sessions].reverse(), [...links].reverse().map((l) => link(l.b, l.a)), p),
			p,
		);
});

test("no two housings overlap, in every preset", () => {
	const many = Array.from({ length: 20 }, (_, i) => ({
		id: "s" + String(i).padStart(2, "0"),
		parent: i % 4 && i < 12 ? "s0" + (i % 4) : undefined,
		harness: i % 3 ? "pi" : "omp",
	}));
	const ls = many.slice(1, 14).map((s, i) => link(s.id, many[(i * 3) % 14]!.id));
	for (const p of PS) {
		const pts = [...arrange(many, ls, p).values()];
		assert.equal(pts.length, 20);
		for (let i = 0; i < pts.length; i++)
			for (let j = i + 1; j < pts.length; j++)
				assert.ok(
					Math.abs(pts[i]!.x - pts[j]!.x) >= NODE_W || Math.abs(pts[i]!.y - pts[j]!.y) >= NODE_H,
					p,
				);
	}
});

test("flow: the busiest agent is in the middle with partners on both sides", () => {
	const p = arrange(sessions, links);
	const hub = p.get("hub")!;
	assert.ok(p.get("a")!.x < hub.x);
	assert.ok(p.get("b")!.x > hub.x);
	assert.ok(p.get("c")!.x < hub.x);
});

test("flow: a level-2 agent sits one column beyond its parent", () => {
	const p = arrange(sessions, links);
	assert.equal(p.get("d")!.x, p.get("a")!.x - (NODE_W + 132));
});

test("flow: unlinked agents sit below in rows of at most 6", () => {
	const idle = Array.from({ length: 9 }, (_, i) => "z" + i);
	const p = arrange([...sessions, ...ids(...idle)], links);
	const lowest = Math.max(...["hub", "a", "b", "c", "d"].map((id) => p.get(id)!.y));
	assert.ok(p.get("e")!.y > lowest && p.get("f")!.y > lowest);
	for (const id of idle) assert.ok(p.get(id)!.y > lowest + NODE_H, id);
	const rows = new Map<number, number>();
	for (const id of idle) rows.set(p.get(id)!.y, (rows.get(p.get(id)!.y) ?? 0) + 1);
	assert.ok(rows.size >= 2);
	assert.ok([...rows.values()].every((n) => n <= 6));
});

test("teams: a child sits below its parent, a lonely agent in the block", () => {
	const p = arrange(sessions, [], "teams");
	assert.ok(p.get("a")!.y > p.get("hub")!.y);
	assert.ok(p.get("d")!.y > p.get("a")!.y);
	assert.ok(p.get("e")!.y > p.get("d")!.y + NODE_H);
});

test("teams: a cycle or a missing parent does not hang", () => {
	const p = arrange(
		[{ id: "x", parent: "y" }, { id: "y", parent: "x" }, { id: "w", parent: "gone" }],
		[],
		"teams",
	);
	assert.equal(p.size, 3);
});

test("harness: groups by harness, wraps 7 into two columns, nothing below", () => {
	const seven = Array.from({ length: 7 }, (_, i) => ({ id: "p" + i, harness: "pi" }));
	const p = arrange([...seven, { id: "o", harness: "omp" }, { id: "n" }], [], "harness");
	assert.equal(new Set([...seven.map((s) => p.get(s.id)!.x)]).size, 2);
	assert.equal(p.get("o")!.x === p.get("n")!.x, false);
	const rows = Math.max(...[...p.values()].map((q) => q.y)) - Math.min(...[...p.values()].map((q) => q.y));
	assert.ok(rows <= 4 * (NODE_H + 58));
});

const row: Pt[] = [{ x: 0, y: 0 }, { x: 400, y: 0 }, { x: 800, y: 0 }];

test("route: facing jacks on a clear run", () => {
	const r = route(row[0]!, row[1]!, row.slice(0, 2))!;
	assert.equal(r.bridge, false);
	assert.deepEqual(r.a, port(row[0]!, "right"));
	assert.deepEqual(r.b, port(row[1]!, "left"));
});

test("route: a housing in between forces a bridge over or under", () => {
	const r = route(row[0]!, row[2]!, row)!;
	assert.equal(r.bridge, true);
	assert.equal(r.a.y, r.b.y);
	assert.ok(r.a.y === -JACK || r.a.y === NODE_H + JACK);
});

test("route: a blocked vertical run passes left or right", () => {
	const col: Pt[] = [{ x: 0, y: 0 }, { x: 0, y: 300 }, { x: 0, y: 600 }];
	const r = route(col[0]!, col[2]!, col)!;
	assert.equal(r.bridge, true);
	assert.equal(r.a.x, r.b.x);
	assert.ok(r.a.x === -JACK || r.a.x === NODE_W + JACK);
});

test("route: a tie goes toward the middle of the board", () => {
	assert.equal(route(row[0]!, row[2]!, [...row, { x: 400, y: 600 }])!.a.y, NODE_H + JACK);
	assert.equal(route(row[0]!, row[2]!, [...row, { x: 400, y: -600 }])!.a.y, -JACK);
});

test("route: no housing, no route", () => {
	assert.equal(route(undefined, row[0], row), null);
});

test("curve starts at a, ends at b and path text says so", () => {
	const r = route(row[0]!, row[1]!, row.slice(0, 2))!;
	const c = curve(r);
	assert.deepEqual([c[0], c[3]], [r.a, r.b]);
	assert.match(pathD(c), /^M[\d.-]+ [\d.-]+C/);
	assert.ok(pathD(c).includes(r.b.x + " " + r.b.y));
});

test("an over-bridge peaks above both jacks", () => {
	const r = route(row[0]!, row[2]!, [...row, { x: 400, y: -600 }])!;
	const c = curve(r);
	const peak = (c[0].y + 3 * c[1].y + 3 * c[2].y + c[3].y) / 8;
	assert.ok(peak < r.a.y && peak < r.b.y);
});

test("exits are finite", () => {
	for (const r of [route(row[0]!, row[1]!, row), route(row[0]!, row[2]!, row)])
		for (const n of exits(curve(r!))) assert.ok(Number.isFinite(n));
});

const flat = (): ReturnType<typeof curve> => [{ x: 0, y: 0 }, { x: 100, y: 0 }, { x: 200, y: 0 }, { x: 300, y: 0 }];

test("a sleeve takes the middle of a free stretch", () => {
	const s = placeSleeve(flat(), 60, 20, 1, [], [])!;
	assert.deepEqual([s.x, s.y, s.vertical], [150, -22, false]);
});

test("a sleeve moves off a housing that covers the middle", () => {
	const s = placeSleeve(flat(), 60, 20, 1, [{ x: 100, y: -60 }], [])!;
	assert.notEqual(s.x, 150);
});

test("no sleeve when every sample is blocked", () => {
	assert.equal(placeSleeve(flat(), 60, 20, 1, [{ x: 0, y: -60 }, { x: 190, y: -60 }], []), null);
});

test("a sleeve keeps clear of a taken rect", () => {
	const taken = { x: 120, y: -40, w: 60, h: 30 };
	const s = placeSleeve(flat(), 60, 20, 1, [], [taken])!;
	const clear =
		s.x + 30 <= taken.x - 8 || s.x - 30 >= taken.x + taken.w + 8 || s.y + 10 <= taken.y - 8 || s.y - 10 >= taken.y + taken.h + 8;
	assert.ok(clear);
});

test("pendingAsks counts per direction and drops answered asks", () => {
	const m = pendingAsks([
		{ id: "1", from: "a", to: "b", expects_reply: true },
		{ id: "2", from: "a", to: "b", expects_reply: true },
		{ id: "3", from: "b", to: "a", reply_to: "1" },
		{ id: "4", from: "b", to: "a", expects_reply: true },
	]);
	assert.deepEqual([...m], [["a\u0000b", 1], ["b\u0000a", 1]]);
});

test("a port sits in the middle of a side, outside the housing", () => {
	const node = { x: 10, y: 20 };
	assert.deepEqual(port(node, "right"), { x: 10 + NODE_W + 9, y: 20 + NODE_H / 2 });
	assert.deepEqual(port(node, "left"), { x: 10 - 9, y: 20 + NODE_H / 2 });
	assert.deepEqual(port(node, "top"), { x: 10 + NODE_W / 2, y: 20 - 9 });
	assert.deepEqual(port(node, "bottom"), { x: 10 + NODE_W / 2, y: 20 + NODE_H + 9 });
});

test("a rows block keeps every row centred, the short last one too", () => {
	const ids = "abcdefgh".split("");
	const p = arrange(ids.map((id) => ({ id })), []);
	const xs = (row: number) =>
		ids.filter((_, i) => Math.floor(i / 4) === row).map((id) => Math.round(p.get(id)!.x));
	assert.deepEqual(xs(1), xs(0));
	assert.ok(Math.abs(xs(0)[0]! + xs(0).at(-1)! + NODE_W) <= 1, "symmetrical about the middle");
});
