import test from "node:test";
import assert from "node:assert/strict";
import {
	arrange,
	cables,
	along,
	curve,
	exits,
	FLY,
	GLIDE_OVERLAP,
	glidePlan,
	harnessPlates,
	JACK,
	leadOf,
	leads,
	NODE_H,
	NODE_W,
	pairKey,
	pathD,
	pendingAsks,
	placeSleeve,
	rackRoute,
	seats,
	PLATE_H,
	RACK_PAD,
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

test("flow: the busiest agent is in the middle with partners beside it", () => {
	const p = arrange(sessions, links);
	const hub = p.get("hub")!;
	const col = (id: string) => Math.round((p.get(id)!.x - hub.x) / (NODE_W + 132));
	for (const id of ["a", "b", "c"]) assert.ok(Math.abs(col(id)) <= 2, id);
});

/** Columns and rows a cluster of n linked agents takes. */
function shape(n: number, mesh: boolean) {
	const ss = Array.from({ length: n }, (_, i) => ({ id: "n" + String(i).padStart(2, "0") }));
	const ls = ss.slice(1).map((s, i) => link(s.id, ss[mesh ? i : 0]!.id));
	const pts = [...arrange(ss, ls).values()];
	return {
		cols: new Set(pts.map((q) => q.x)).size,
		rows: Math.max(...[...new Set(pts.map((q) => q.x))].map((x) => pts.filter((q) => q.x === x).length)),
		pts,
	};
}

test("flow: 14 agents take at least 4 columns and at most 4 rows, 8 take at most 3 rows", () => {
	for (const mesh of [false, true]) {
		const big = shape(14, mesh);
		assert.ok(big.cols >= 4 && big.rows <= 4, `14: ${big.cols} x ${big.rows}`);
		const small = shape(8, mesh);
		assert.ok(small.rows <= 3, `8: ${small.cols} x ${small.rows}`);
		for (const { pts } of [big, small])
			for (let i = 0; i < pts.length; i++)
				for (let j = i + 1; j < pts.length; j++)
					assert.ok(
						Math.abs(pts[i]!.x - pts[j]!.x) >= NODE_W || Math.abs(pts[i]!.y - pts[j]!.y) >= NODE_H,
					);
	}
});

test("flow: agents that only talk to each other sit beside each other, and no swap shortens the cables", () => {
	const ss = [{ id: "hub" }, { id: "p1" }, { id: "p2" }, { id: "x" }, { id: "y" }, { id: "idle" }, { id: "z" }];
	const ls = [link("hub", "p1"), link("hub", "p2"), link("x", "y")];
	const p = arrange(ss, ls);
	const d = (q: Map<string, Pt>, u: string, v: string) =>
		Math.abs(q.get(u)!.x - q.get(v)!.x) + Math.abs(q.get(u)!.y - q.get(v)!.y);
	assert.ok(d(p, "x", "y") <= NODE_W + 132 + NODE_H + 58, "the pair that only talks to each other is split");
	const now = ls.reduce((n, { a, b }) => n + d(p, a, b), 0);
	for (let i = 0; i < ss.length; i++)
		for (let j = i + 1; j < ss.length; j++) {
			const q = new Map(p);
			q.set(ss[i]!.id, p.get(ss[j]!.id)!), q.set(ss[j]!.id, p.get(ss[i]!.id)!);
			assert.ok(ls.reduce((n, { a, b }) => n + d(q, a, b), 0) >= now, "a swap would shorten the cables");
		}
});

test("flow: unlinked agents fill free grid cells, the rest sit below in rows of at most 6", () => {
	const idle = Array.from({ length: 12 }, (_, i) => "z" + i);
	const p = arrange([...sessions, ...ids(...idle)], links);
	const lowest = Math.max(...["hub", "a", "b", "c", "d"].map((id) => p.get(id)!.y));
	const below = [...idle, "e", "f"].filter((id) => p.get(id)!.y > lowest + NODE_H);
	assert.ok(below.length >= 1);
	const rows = new Map<number, number>();
	for (const id of below) rows.set(p.get(id)!.y, (rows.get(p.get(id)!.y) ?? 0) + 1);
	assert.ok([...rows.values()].every((n) => n <= 6));
	// A mesh with one agent short of a full grid gives that agent the free cell.
	const r = [...arrange([...Array.from({ length: 13 }, (_, i) => ({ id: "m" + String(i).padStart(2, "0") })), { id: "lone" }],
		Array.from({ length: 12 }, (_, i) => link("m" + String(i + 1).padStart(2, "0"), "m00"))).values()];
	assert.ok(new Set(r.map((pt) => pt.x)).size >= 4 && Math.max(...[...new Set(r.map((pt) => pt.x))].map((x) => r.filter((pt) => pt.x === x).length)) <= 4);
});

/** Width to height of a layout's bounding box. */
const aspect = (p: Map<string, Pt>) => {
	const xs = [...p.values()].map((q) => q.x),
		ys = [...p.values()].map((q) => q.y);
	return (Math.max(...xs) - Math.min(...xs) + NODE_W) / (Math.max(...ys) - Math.min(...ys) + NODE_H);
};

test("flow and teams: 8, 14 and 20 agents fill a box within 15 percent of 2.1 to 1", () => {
	for (const n of [8, 14, 20])
		for (const shape of ["idle", "chain", "tree"]) {
			const ss = Array.from({ length: n }, (_, i) => ({
				id: "n" + String(i).padStart(2, "0"),
				// a lead with two helpers; the rest stand alone
				parent: shape === "tree" && i > 0 && i < 3 ? "n00" : undefined,
			}));
			const ls = shape === "chain" ? ss.slice(1).map((s, i) => link(s.id, ss[i]!.id)) : [];
			for (const preset of ["flow", "teams"] as const) {
				const a = aspect(arrange(ss, ls, preset));
				if (preset === "teams" && shape === "chain") continue; // no spawn lineage: same as idle
				assert.ok(Math.abs(a / 2.1 - 1) <= 0.15, `${preset} ${shape} ${n}: ${a.toFixed(2)}`);
			}
		}
});

test("a cable shorter than 140px is a straight line", () => {
	const a = { x: 0, y: 0 };
	const c = curve({ a, b: { x: 90, y: 60 }, vertical: false, down: true, side: 1, bridge: false });
	assert.deepEqual([c[1], c[2]], [{ x: 30, y: 20 }, { x: 60, y: 40 }]);
});

test("along walks the curve from either end", () => {
	const c = curve({ a: { x: 0, y: 0 }, b: { x: 300, y: 0 }, vertical: false, down: true, side: 1, bridge: false });
	assert.ok(Math.abs(along(c, 20).x - 20) < 1 && Math.abs(along(c, 20, true).x - 280) < 1);
});

test("teams: a child sits below its parent, a lonely agent in the block", () => {
	const p = arrange(sessions, [], "teams");
	assert.ok(p.get("a")!.y > p.get("hub")!.y);
	assert.ok(p.get("d")!.y > p.get("a")!.y);
	assert.ok(p.get("e")!.y > p.get("d")!.y + NODE_H);
});

test("leadOf: reports_to wins, parent is the fallback, a lead that left counts for nothing", () => {
	const ids = new Set(["lead", "boss", "kid"]);
	assert.equal(leadOf({ id: "kid", parent: "boss", reportsTo: "lead" }, ids), "lead");
	assert.equal(leadOf({ id: "kid", parent: "boss", reportsTo: "gone" }, ids), "boss");
	assert.equal(leadOf({ id: "kid", parent: "gone", reportsTo: "gone" }, ids), undefined);
	assert.equal(leadOf({ id: "kid", reportsTo: "kid" }, ids), undefined);
	assert.deepEqual([...leads([{ id: "a", reportsTo: "b" }, { id: "b" }, { id: "c", parent: "zz" }])], [["a", "b"]]);
});

test("teams: reports_to places a child under its lead, parent is the fallback, a lead that left leaves a root", () => {
	const p = arrange([{ id: "l" }, { id: "p" }, { id: "r", reportsTo: "l", parent: "p" }, { id: "f", parent: "p" }], [], "teams");
	assert.ok(p.get("r")!.y > p.get("l")!.y && p.get("f")!.y > p.get("p")!.y);
	assert.ok(p.get("l")!.y < p.get("r")!.y && p.get("p")!.y < p.get("f")!.y);
	const q = arrange([{ id: "x", reportsTo: "gone" }, { id: "y", reportsTo: "x" }], [], "teams");
	assert.ok(q.get("y")!.y > q.get("x")!.y);
});

test("teams: a cycle or a missing parent does not hang", () => {
	const p = arrange(
		[{ id: "x", parent: "y" }, { id: "y", parent: "x" }, { id: "w", parent: "gone" }],
		[],
		"teams",
	);
	assert.equal(p.size, 3);
});

test("harness: one rack per harness, at most three housings to a column, a rack continues in a second column", () => {
	const seven = Array.from({ length: 7 }, (_, i) => ({ id: "p" + i, harness: "pi" }));
	const five = Array.from({ length: 5 }, (_, i) => ({ id: "q" + i, harness: "omp" }));
	const p = arrange([...seven, ...five, { id: "n" }], [], "harness");
	const cols = (ids: { id: string }[]) => [...new Set(ids.map((s) => p.get(s.id)!.x))];
	assert.equal(cols(seven).length, 3);
	assert.equal(cols(five).length, 2);
	for (const c of [...cols(seven), ...cols(five)]) assert.ok([...p.values()].filter((q) => q.x === c).length <= 3);
	assert.equal(p.get("n")!.x === p.get("q0")!.x, false);
});

/** A mesh of 14 agents on 7 harnesses, 5 3 2 1 1 1 1, as the demo has. */
const demo = [["pi", 5], ["codex", 3], ["muse", 2], ["omp", 1], ["shell", 1], ["claude", 1], ["droid", 1]].flatMap(([h, n]) =>
	Array.from({ length: n as number }, (_, i) => ({ id: h + i, harness: h as string })),
);

test("harness: 14 agents on 7 harnesses fit the free rectangle at 0.86 or more, racks side by side, the biggest first", () => {
	const racks = harnessPlates(demo, []);
	assert.deepEqual(racks.map((r) => r.label), ["pi", "codex", "muse", "claude", "droid", "omp", "shell"]);
	assert.equal(racks[1]!.w, 220);
	const x0 = Math.min(...racks.map((r) => r.slot.x)), x1 = Math.max(...racks.map((r) => r.slot.x + r.w));
	const y0 = Math.min(...racks.map((r) => r.slot.y)), y1 = Math.max(...racks.map((r) => r.slot.y + r.h));
	assert.ok(Math.min(1416 / (x1 - x0), 604 / (y1 - y0)) >= 0.86, `${x1 - x0} x ${y1 - y0}`);
	assert.ok(new Set(racks.map((r) => r.row)).size >= 2, "wraps to a second row when it is too wide");
	// housings stand inside their rack, under its faceplate
	const at = arrange(demo, []  , "harness");
	for (const r of racks)
		for (const id of r.ids) {
			const q = at.get(id)!;
			assert.ok(q.x >= r.slot.x + RACK_PAD - 1 && q.x + NODE_W <= r.slot.x + r.w && q.y >= r.slot.y + PLATE_H && q.y + NODE_H <= r.slot.y + r.h);
		}
});

test("rack route: neighbours in a column meet top to bottom, racks side by side through the gap, the rest arch outside the room", () => {
	const racks = harnessPlates(demo, []);
	const at = arrange(demo, [], "harness");
	const seat = seats(racks);
	const go = (x: string, y: string) => rackRoute(at.get(x), at.get(y), seat.get(x), seat.get(y), racks)!;
	const ids = (r: number) => racks[r]!.ids;
	const first = racks.filter((r) => r.row === 0);
	assert.equal(go(ids(0)[0]!, ids(0)[1]!).vertical, true);
	assert.equal(go(ids(0)[0]!, ids(0)[1]!).bridge, false);
	const far = go(first[0]!.ids.at(-1)!, first.at(-1)!.ids[0]!);
	assert.equal(far.bridge, true);
	const c = curve(far);
	assert.ok((c[0].y + 3 * c[1].y + 3 * c[2].y + c[3].y) / 8 < Math.min(...racks.map((r) => r.slot.y)), "the arch peaks above the room");
	assert.equal(go(first[1]!.ids[0]!, first[2]!.ids[0]!).bridge, false, "adjacent racks: through the gap");
	assert.equal(rackRoute(undefined, at.get(ids(0)[0]!), undefined, seat.get(ids(0)[0]!), racks), null);
});

test("teams: a wide tree wraps onto more rows so the box takes the shape of the free rectangle", () => {
	const lead = [{ id: "lead" }, ...Array.from({ length: 13 }, (_, i) => ({ id: "w" + String(i).padStart(2, "0"), parent: "lead" }))];
	const p = arrange(lead, [], "teams");
	assert.ok(new Set([...p.values()].map((q) => q.y)).size >= 3, "children fill more than one line");
	assert.ok(aspect(p) < 3 && aspect(p) > 1.4, aspect(p).toFixed(2));
	for (const [id, q] of p) if (id !== "lead") assert.ok(q.y > p.get("lead")!.y);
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
	const rows = [...new Set([...p.values()].map((q) => q.y))].sort((u, v) => u - v);
	const xs = (y: number) => [...p.values()].filter((q) => q.y === y).map((q) => q.x).sort((u, v) => u - v);
	assert.ok(rows.length >= 2);
	for (const y of rows) assert.ok(Math.abs(xs(y)[0]! + xs(y).at(-1)! + NODE_W) <= 1, "each row is symmetrical about the middle");
});

test("racks: one per harness with its count, unknown without a harness", () => {
	const seven = Array.from({ length: 7 }, (_, i) => ({ id: "p" + i, harness: "pi" }));
	const racks = harnessPlates([...seven, { id: "o", harness: "omp" }, { id: "n" }], []);
	assert.deepEqual(racks.map((r) => [r.label, r.count, r.cols]), [["pi", 7, 3], ["unknown", 1, 1], ["omp", 1, 1]]);
});

test("a bridge over the top of a column with a plate goes under it instead", () => {
	const from = { x: 0, y: 0 },
		to = { x: 660, y: 0 },
		mid = { x: 330, y: 0 };
	const plate = { x: 330, y: -136 };
	const without = route(from, to, [from, to, mid])!;
	assert.equal(without.bridge, true);
	const withPlate = route(from, to, [from, to, mid], [plate])!;
	assert.equal(withPlate.down, true);
	assert.ok(withPlate.a.y > NODE_H);
});

test("a glide ends where the layout puts each housing and never overlaps more than the allowance", () => {
	// Two rows of four whose neighbours trade places: every housing travels, and each pair crosses itself once.
	const from = new Map<string, Pt>();
	const to = new Map<string, Pt>();
	const cell = (i: number): Pt => ({ x: (i % 4) * 328, y: Math.floor(i / 4) * 154 });
	for (let i = 0; i < 8; i++) {
		from.set("h" + i, cell(i));
		to.set("h" + i, cell(i ^ 1));
	}
	const plan = glidePlan(from, to);
	assert.deepEqual([...plan(1)], [...to]);
	assert.deepEqual([...plan(0)], [...from]);
	let worst = 0;
	for (let t = 0; t <= 1; t += 0.004) {
		// A flying housing is drawn at FLY, about its middle.
		const r = [...plan(t).values()].map((p) => ({ x: p.x + (NODE_W * (1 - FLY)) / 2, y: p.y + (NODE_H * (1 - FLY)) / 2, w: NODE_W * FLY, h: NODE_H * FLY }));
		let n = 0;
		for (let i = 0; i < r.length; i++)
			for (let j = i + 1; j < r.length; j++) if (r[i]!.x < r[j]!.x + r[j]!.w && r[j]!.x < r[i]!.x + r[i]!.w && r[i]!.y < r[j]!.y + r[j]!.h && r[j]!.y < r[i]!.y + r[i]!.h) n++;
		worst = Math.max(worst, n);
	}
	assert.ok(worst <= GLIDE_OVERLAP, "overlapping pairs: " + worst);
});
