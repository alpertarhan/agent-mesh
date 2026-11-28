// Pure board layout and cable bundling. No React and no imports, so it runs under
// node --test directly.

export type Kind = "ask" | "reply" | "send";
export type Pt = { x: number; y: number };
export interface LayoutSession {
	id: string;
	parent?: string;
	harness?: string;
}
export interface LayoutTraffic {
	id: string;
	from: string;
	to: string;
	at: unknown;
	reply_to?: string | null;
	expects_reply?: boolean | null;
	preview?: string;
}
export interface Cable {
	/** Both ids in lexical order, joined with a NUL */
	key: string;
	a: string;
	b: string;
	asks: number;
	replies: number;
	sends: number;
	/** The newest message first */
	recent: LayoutTraffic[];
}
export const NODE_W = 196;
export const NODE_H = 96;
/** A cable meets the housing at a jack this far outside the node box. */
export const JACK = 9;

export const kindOf = (t: LayoutTraffic): Kind =>
	t.reply_to ? "reply" : t.expects_reply ? "ask" : "send";

export function toMs(at: unknown): number {
	const n = typeof at === "number" ? at : Number(at);
	if (Number.isFinite(n) && at !== "" && at !== null) return n;
	const d = Date.parse(String(at));
	return Number.isFinite(d) ? d : 0;
}
const byNewest = (x: LayoutTraffic, y: LayoutTraffic) =>
	toMs(y.at) - toMs(x.at) || (x.id < y.id ? 1 : x.id > y.id ? -1 : 0);

export const pairKey = (a: string, b: string) =>
	a < b ? a + "\u0000" + b : b + "\u0000" + a;

/** One cable per unordered pair of known agents that exchanged at least one message. */
export function cables(
	traffic: LayoutTraffic[],
	known: Set<string>,
	recent = 12,
): Cable[] {
	const map = new Map<string, Cable>();
	for (const t of [...traffic].sort(byNewest)) {
		if (!known.has(t.from) || !known.has(t.to) || t.from === t.to) continue;
		const key = pairKey(t.from, t.to);
		let c = map.get(key);
		if (!c)
			map.set(
				key,
				(c = {
					key,
					a: key.slice(0, key.indexOf("\u0000")),
					b: key.slice(key.indexOf("\u0000") + 1),
					asks: 0,
					replies: 0,
					sends: 0,
					recent: [],
				}),
			);
		const k = kindOf(t);
		if (k === "ask") c.asks++;
		else if (k === "reply") c.replies++;
		else c.sends++;
		if (c.recent.length < recent) c.recent.push(t);
	}
	return [...map.values()];
}

export type Side = "left" | "right" | "top" | "bottom";
/** Where a cable meets a housing: a jack in the middle of one of its sides. */
export function port(node: Pt, side: Side): Pt {
	return {
		x: node.x + (side === "right" ? NODE_W + JACK : side === "left" ? -JACK : NODE_W / 2),
		y: node.y + (side === "bottom" ? NODE_H + JACK : side === "top" ? -JACK : NODE_H / 2),
	};
}

export type Preset = "flow" | "teams" | "harness";
/** Toolbar order. hint is one plain sentence for a tooltip. */
export const PRESETS: readonly { id: Preset; label: string; hint: string }[] = [
	{ id: "flow", label: "Flow", hint: "The busiest agent in the middle, its partners beside it, theirs further out." },
	{ id: "teams", label: "Teams", hint: "Who started whom: parents above the agents they spawned." },
	{ id: "harness", label: "Harness", hint: "One column per harness." },
];

const COL = NODE_W + 132;
const ROW = NODE_H + 58;
const GAP = ROW * 0.5 + 46; // between the graph and the rows block
const cmp = (x: string, y: string) => (x < y ? -1 : x > y ? 1 : 0);
/** Swap pairs of agents, the busiest staying put, until no swap shortens the cables. Ties break by name. */
function settle(to: Map<string, Pt>, links: Pick<Cable, "a" | "b">[], fixed: string) {
	const step = (p: Pt, q: Pt) => Math.abs(p.x - q.x) + Math.abs(p.y - q.y);
	const length = () => {
		let n = 0;
		for (const { a, b } of links) if (to.has(a) && to.has(b)) n += step(to.get(a)!, to.get(b)!);
		return n;
	};
	const ids = [...to.keys()].filter((id) => id !== fixed).sort(cmp);
	for (let best = Infinity; best > 0; ) {
		best = 0;
		const now = length();
		let pair: [string, string] | null = null;
		for (let i = 0; i < ids.length; i++)
			for (let j = i + 1; j < ids.length; j++) {
				const p = to.get(ids[i]!)!,
					q = to.get(ids[j]!)!;
				to.set(ids[i]!, q), to.set(ids[j]!, p);
				const gain = now - length();
				to.set(ids[i]!, p), to.set(ids[j]!, q);
				if (gain > best) (best = gain), (pair = [ids[i]!, ids[j]!]);
			}
		if (!pair) break;
		const [u, v] = pair;
		const pu = to.get(u)!,
			pv = to.get(v)!;
		to.set(u, pv), to.set(v, pu);
	}
}

/** Centred rows of at most 6 starting at y = 0 (wide rather than tall: the board is a landscape). */
function agents(ids: string[], top: number, out: Map<string, Pt>, columns?: number) {
	const per = columns ?? Math.min(6, Math.max(1, Math.ceil(Math.sqrt(ids.length * 1.8))));
	ids.forEach((id, i) => {
		const n = Math.min(per, ids.length - i + (i % per)); // agents in this row
		out.set(id, { x: ((i % per) - (n - 1) / 2) * COL, y: top + Math.floor(i / per) * ROW });
	});
}
/** Agents that talk to each other sit side by side: breadth-first from the busiest. */
function byTraffic(ids: string[], links: Pick<Cable, "a" | "b">[]): string[] {
	const want = new Set(ids);
	const near = new Map<string, Set<string>>();
	for (const { a, b } of links) {
		if (a === b || !want.has(a) || !want.has(b)) continue;
		(near.get(a) ?? near.set(a, new Set()).get(a)!).add(b);
		(near.get(b) ?? near.set(b, new Set()).get(b)!).add(a);
	}
	const rank = (x: string, y: string) =>
		(near.get(y)?.size ?? 0) - (near.get(x)?.size ?? 0) || cmp(x, y);
	const order: string[] = [];
	const done = new Set<string>();
	for (const start of [...ids].sort(rank)) {
		for (const queue = [start]; queue.length; ) {
			const id = queue.shift()!;
			if (done.has(id)) continue;
			done.add(id);
			order.push(id);
			queue.push(...[...(near.get(id) ?? [])].filter((p) => !done.has(p)).sort(rank));
		}
	}
	return order;
}

/** First row of the block below everything placed so far. */
const below = (out: Map<string, Pt>) =>
	out.size ? Math.max(...[...out.values()].map((p) => p.y)) + NODE_H / 2 + GAP : 0;

/** Centre the placed housings on x = 0 by the mean of the outermost centres. */
function centreX(out: Map<string, Pt>) {
	if (!out.size) return;
	const xs = [...out.values()].map((p) => p.x);
	const m = (Math.min(...xs) + Math.max(...xs)) / 2;
	for (const p of out.values()) p.x -= m;
}

/** Width to height Flow and Teams aim for: the free rectangle between the console rail and the tape of a 1440 x 900 window. */
export const ASPECT = 2.1;
const extent = (m: Map<string, Pt>) => {
	const xs = [...m.values()].map((p) => p.x);
	const ys = [...m.values()].map((p) => p.y);
	return { w: Math.max(...xs) - Math.min(...xs) + NODE_W, h: Math.max(...ys) - Math.min(...ys) + NODE_H };
};
const lean = (m: Map<string, Pt>) => {
	const { w, h } = extent(m);
	return Math.abs(Math.log(w / h / ASPECT));
};
/** Spacing never makes a box bigger than the free rectangle of a 1440 x 900 window holds at the Fit floor of 0.86. */
const ROOM = { w: 1646, h: 700 };
/** A copy spaced out towards ASPECT: rows move apart when it is too wide (up to 1.5x), columns when too tall (up to 1.3x). */
function spaced(m: Map<string, Pt>): Map<string, Pt> {
	const out = new Map([...m].map(([id, p]) => [id, { ...p }] as const));
	if (out.size < 2) return out;
	const { w, h } = extent(out);
	const tall = w / h > ASPECT;
	const axis = tall ? "y" : "x";
	const [now, box, want] = tall ? [h - NODE_H, NODE_H, w / ASPECT] : [w - NODE_W, NODE_W, h * ASPECT];
	if (now <= 0) return out;
	const k = clamp((want - box) / now, 1, Math.min(tall ? 1.5 : 1.3, Math.max(1, ((tall ? ROOM.h : ROOM.w) - box) / now)));
	const vs = [...out.values()];
	const mid = (Math.min(...vs.map((p) => p[axis])) + Math.max(...vs.map((p) => p[axis]))) / 2;
	for (const p of vs) (p as Pt)[axis] = mid + (p[axis] - mid) * k;
	return out;
}
/** The candidate whose spaced-out box is nearest ASPECT (the first of equals), spaced out, and its index. */
function nearest(candidates: Map<string, Pt>[]): [Map<string, Pt>, number] {
	let best = spaced(candidates[0]!);
	let at = 0;
	let gap = lean(best);
	candidates.forEach((c, i) => {
		const s = spaced(c);
		const g = lean(s);
		if (g < gap - 1e-9) (gap = g), (best = s), (at = i);
	});
	return [best, at];
}
const slot = (s: number) => (s % 2 ? (s + 1) / 2 : -s / 2); // columns 0, 1, -1, 2, -2, ...

function flow(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[], out: Map<string, Pt>) {
	const adj = new Map<string, Set<string>>();
	for (const { a, b } of links) {
		if (a === b) continue;
		if (!adj.has(a)) adj.set(a, new Set());
		if (!adj.has(b)) adj.set(b, new Set());
		adj.get(a)!.add(b);
		adj.get(b)!.add(a);
	}
	const deg = (id: string) => adj.get(id)?.size ?? 0;
	const rank = (x: string, y: string) => deg(y) - deg(x) || cmp(x, y);
	const seen = new Set<string>();
	const comps: string[][] = [];
	for (const start of [...adj.keys()].sort(cmp)) {
		if (seen.has(start)) continue;
		// Flood first to find the component, then walk it from its busiest agent.
		const members = [start];
		seen.add(start);
		for (let i = 0; i < members.length; i++)
			for (const p of adj.get(members[i]!)!)
				if (!seen.has(p)) (seen.add(p), members.push(p));
		const order = [members.sort(rank)[0]!];
		for (let i = 0; i < order.length; i++)
			for (const p of [...adj.get(order[i]!)!].sort(rank))
				if (!order.includes(p)) order.push(p);
		comps.push(order);
	}
	comps.sort((x, y) => y.length - x.length || cmp(x[0]!, y[0]!));
	// Partners come right after the agent that reached them, so they land in the same or the next column.
	const all = comps.flat();
	const idle = sessions.map((s) => s.id).filter((id) => !adj.has(id)).sort(cmp);
	/** Fill columns from the middle out, rows per column, so the cluster is cols wide. */
	const place = (cols: number, to: Map<string, Pt>) => {
		const per = Math.ceil(all.length / cols);
		// Agents with no traffic take the free cells of the grid first; the rest go below.
		const fill = Math.max(0, Math.min(idle.length, cols * per - all.length));
		const grid = [...all, ...idle.slice(0, fill)];
		const y = new Map<string, number>();
		for (let s = 0; s * per < grid.length; s++) {
			const list = grid.slice(s * per, (s + 1) * per);
			let rows: string[];
			if (s === 0) {
				// The busiest agent takes the middle of the middle column.
				rows = [];
				list.forEach((id, i) => (i % 2 ? rows.unshift(id) : rows.push(id)));
			} else {
				const near = (id: string) => {
					const ys = [...(adj.get(id) ?? [])].map((p) => y.get(p)).filter((v) => v !== undefined);
					return ys.length ? mean(ys) : 0;
				};
				rows = [...list].sort((p, q) => near(p) - near(q) || rank(p, q));
			}
			rows.forEach((id, i) => {
				// A short column keeps to the grid of full ones, so the cluster has `per` rows.
				y.set(id, (i + Math.floor((per - rows.length) / 2) - (per - 1) / 2) * ROW);
				to.set(id, { x: slot(s) * COL, y: y.get(id)! });
			});
		}
		centreX(to);
		return idle.slice(fill);
	};
	// The column count (and, for agents below, the row length) that brings the box nearest ASPECT.
	const options: Map<string, Pt>[] = [];
	for (let cols = 1; cols <= Math.max(1, all.length); cols++) {
		const to = new Map<string, Pt>();
		const rest = place(cols, to);
		for (let per = 1; per <= Math.max(1, Math.min(6, rest.length)); per++) {
			const c = new Map([...to].map(([id, p]) => [id, { ...p }] as const));
			agents(rest, below(c), c, rest.length ? per : undefined);
			options.push(c);
		}
	}
	// Spacing depends only on the set of places, so the swaps that shorten cables come after it.
	const best = nearest(options)[0];
	if (all.length) settle(best, links, all[0]!);
	for (const [id, p] of best) out.set(id, p);
}

function teams(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[], out: Map<string, Pt>) {
	const ids = new Set(sessions.map((s) => s.id));
	const kids = new Map<string, string[]>();
	const hasParent = new Set<string>();
	for (const s of sessions) {
		if (!s.parent || s.parent === s.id || !ids.has(s.parent)) continue;
		hasParent.add(s.id);
		(kids.get(s.parent) ?? kids.set(s.parent, []).get(s.parent)!).push(s.id);
	}
	for (const l of kids.values()) l.sort(cmp);
	type T = { id: string; kids: T[]; width: number };
	const done = new Set<string>();
	// A node already placed (a cycle) is skipped, so every cycle member becomes a root once.
	const grow = (id: string): T => {
		done.add(id);
		const t: T = { id, kids: [], width: 0 };
		for (const k of kids.get(id) ?? []) if (!done.has(k)) t.kids.push(grow(k));
		t.width = Math.max(1, t.kids.reduce((n, k) => n + k.width, 0));
		return t;
	};
	const sorted = [...kids.keys()].sort(cmp);
	const roots = sorted.filter((id) => !hasParent.has(id)).map(grow);
	for (const id of sorted) if (!done.has(id)) roots.push(grow(id));
	const count = (t: T): number => 1 + t.kids.reduce((n, k) => n + count(k), 0);
	const size = new Map(roots.map((t) => [t, count(t)]));
	roots.sort((p, q) => size.get(q)! - size.get(p)! || cmp(p.id, q.id));
	const pitch = NODE_W + 56;
	const put = (t: T, start: number, depth: number) => {
		out.set(t.id, { x: (start + t.width / 2) * pitch, y: depth * ROW });
		for (const k of t.kids) (put(k, start, depth + 1), (start += k.width));
	};
	let start = 0;
	for (const t of roots) (put(t, start, 0), (start += t.width + 1));
	centreX(out);
	const rest = byTraffic(sessions.map((s) => s.id).filter((id) => !out.has(id)), links);
	const options: Map<string, Pt>[] = [];
	for (let per = 1; per <= Math.max(1, Math.min(6, rest.length)); per++) {
		const c = new Map([...out].map(([id, p]) => [id, { ...p }] as const));
		agents(rest, below(c), c, rest.length ? per : undefined);
		options.push(c);
	}
	for (const [id, p] of nearest(options)[0]) out.set(id, p);
}

/** One list of ids per Harness column, largest harness first; a harness of more than five agents continues in the next column. */
function harnessColumns(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[]) {
	const groups = new Map<string, string[]>();
	for (const s of sessions) {
		const h = s.harness || "agent";
		(groups.get(h) ?? groups.set(h, []).get(h)!).push(s.id);
	}
	const cols: { harness: string; ids: string[] }[] = [];
	const order = [...groups].sort((p, q) => q[1].length - p[1].length || cmp(p[0], q[0]));
	for (const [h, ids] of order) {
		const ordered = byTraffic(ids, links);
		for (let i = 0; i < ordered.length; i += 5) cols.push({ harness: h === "agent" ? "" : h, ids: ordered.slice(i, i + 5) });
	}
	return cols;
}
function harness(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[], out: Map<string, Pt>) {
	const cols = harnessColumns(sessions, links).map((c) => c.ids);
	cols.forEach((ids, c) =>
		ids.forEach((id, r) =>
			out.set(id, { x: (c - (cols.length - 1) / 2) * COL, y: (r - (ids.length - 1) / 2) * ROW }),
		),
	);
}

/** A plate is as wide as a housing and this tall; it sits one row above the top housing of its column. */
export const PLATE_H = 26;
export interface Plate {
	key: string;
	/** "unknown" for agents without a harness */
	label: string;
	count: number;
	/** Top-left of the row above the column's top housing: what Fit and cable routing treat as a housing. */
	slot: Pt;
}
/** Harness layout only: one plate per column, following wherever its top housing is now. */
export function harnessPlates(
	sessions: LayoutSession[],
	links: Pick<Cable, "a" | "b">[],
	at: (id: string) => Pt | undefined,
): Plate[] {
	return harnessColumns(sessions, links).flatMap((c) => {
		const top = c.ids.map((id) => at(id)).filter((p): p is Pt => !!p).sort((p, q) => p.y - q.y)[0];
		return top
			? [{ key: c.ids[0]!, label: c.harness || "unknown", count: c.ids.length, slot: { x: top.x, y: top.y - ROW } }]
			: [];
	});
}

/** Top-left corners. Deterministic and independent of input order. */
export function arrange(
	sessions: LayoutSession[],
	links: Pick<Cable, "a" | "b">[],
	preset: Preset = "flow",
): Map<string, Pt> {
	const out = new Map<string, Pt>();
	if (preset === "teams") teams(sessions, links, out);
	else if (preset === "harness") harness(sessions, links, out);
	else flow(sessions, links, out);
	for (const p of out.values()) {
		p.x = Math.round(p.x - NODE_W / 2);
		p.y = Math.round(p.y - NODE_H / 2);
	}
	return out;
}

export type Route = {
	a: Pt;
	b: Pt;
	/** The cable leaves through top/bottom jacks (else left/right). */
	vertical: boolean;
	/** Vertical: the second control leaves a downward; else it leaves to the right. */
	down: boolean;
	/** A label beside a vertical cable goes to this side of it. */
	side: 1 | -1;
	/** Both ends leave the same way, so the cable arches over or around something. */
	bridge: boolean;
	/** Control length of a bridge that must clear the whole cluster. */
	k?: number;
};

export interface Rect {
	x: number;
	y: number;
	w: number;
	h: number;
}
const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));
const mean = (v: number[]) => v.reduce((s, n) => s + n, 0) / v.length;
/** Positive-area overlap. */
const hit = (p: Rect, q: Rect) =>
	p.x < q.x + q.w && q.x < p.x + p.w && p.y < q.y + q.h && q.y < p.y + p.h;
const housing = (p: Pt, pad: number): Rect => ({
	x: p.x - pad,
	y: p.y - pad,
	w: NODE_W + 2 * pad,
	h: NODE_H + 2 * pad,
});
const same = (p: Pt, q: Pt) => p.x === q.x && p.y === q.y;

/**
 * Jacks for a cable between two housings, bridging around any housing in between.
 * plates are the rows reserved for harness plates: they block like housings, and a bridge that
 * would cross one takes the other side whenever that side is clear of them.
 */
export function route(from: Pt | undefined, to: Pt | undefined, boxes: Pt[], plates: Pt[] = []): Route | null {
	if (!from || !to) return null;
	const others = boxes.filter((p) => !same(p, from) && !same(p, to));
	const onPlate = (r: Rect) => plates.filter((p) => hit(housing(p, 6), r)).length;
	const blockers = (r: Rect) => others.filter((p) => hit(housing(p, 6), r)).length + onPlate(r);
	const dx = to.x - from.x;
	const dy = to.y - from.y;
	const mx = boxes.length ? mean(boxes.map((p) => p.x)) : 0;
	const my = boxes.length ? mean(boxes.map((p) => p.y)) : 0;
	const side: 1 | -1 = (from.x + to.x) / 2 >= mx ? 1 : -1;
	const vertical = Math.abs(dy) > Math.abs(dx) * 1.15;
	const fa = port(from, vertical ? (dy > 0 ? "bottom" : "top") : dx >= 0 ? "right" : "left");
	const fb = port(to, vertical ? (dy > 0 ? "top" : "bottom") : dx >= 0 ? "left" : "right");
	const run = bounds(fa, fb, 14);
	const facing: Route = { a: fa, b: fb, vertical, down: vertical ? dy > 0 : dx >= 0, side, bridge: false };
	if (!blockers(run)) return facing;
	// A horizontal run arches over/under (top/bottom jacks); a vertical one passes left/right.
	const opts: { s1: Side; s2: Side; sign: 1 | -1; towards: boolean }[] = vertical
		? [
				{ s1: "left", s2: "left", sign: -1, towards: mx <= (from.x + to.x) / 2 },
				{ s1: "right", s2: "right", sign: 1, towards: mx > (from.x + to.x) / 2 },
			]
		: [
				{ s1: "top", s2: "top", sign: -1, towards: my <= (from.y + to.y) / 2 },
				{ s1: "bottom", s2: "bottom", sign: 1, towards: my > (from.y + to.y) / 2 },
			];
	let best: Route | null = null;
	let bestN = Infinity;
	for (const o of opts) {
		const r: Route = {
			a: port(from, o.s1),
			b: port(to, o.s2),
			vertical: !vertical,
			down: o.sign > 0,
			side,
			bridge: true,
		};
		const reach = 0.75 * arch(r) + 12;
		const box = bounds(r.a, r.b, 14);
		if (vertical) o.sign < 0 ? ((box.x -= reach), (box.w += reach)) : (box.w += reach);
		else o.sign < 0 ? ((box.y -= reach), (box.h += reach)) : (box.h += reach);
		const n = blockers(box) + 1000 * onPlate(box);
		if (n < bestN || (n === bestN && o.towards)) (best = r, (bestN = n));
	}
	// A cable that spans three or more columns goes around the outside of the cluster, not between its rows.
	if (best?.bridge && best.vertical && Math.abs(dx) >= 3 * COL - 1) {
		const mid = (best.a.y + best.b.y) / 2;
		const all = [...boxes, ...plates];
		const edge = best.down
			? Math.max(...all.map((p) => p.y)) + NODE_H + 40
			: Math.min(...all.map((p) => p.y)) - 40;
		best.k = Math.max(arch(best), (best.down ? edge - mid : mid - edge) / 0.75);
	}
	return best;
}
function bounds(a: Pt, b: Pt, pad: number): Rect {
	const x = Math.min(a.x, b.x) - pad;
	const y = Math.min(a.y, b.y) - pad;
	return { x, y, w: Math.max(a.x, b.x) + pad - x, h: Math.max(a.y, b.y) + pad - y };
}
/** Control length k of a bridge. */
const arch = (r: Route) => r.k ?? clamp(0.35 * Math.abs(r.vertical ? r.b.y - r.a.y : r.b.x - r.a.x), 120, 260);

export type Curve = [Pt, Pt, Pt, Pt];
/** A cable whose jacks are closer than this is drawn straight. */
const STRAIGHT = 140;
/** The point of a cubic at t. */
export function pointAt([p0, p1, p2, p3]: Curve, t: number): Pt {
	const u = 1 - t;
	return {
		x: u * u * u * p0.x + 3 * u * u * t * p1.x + 3 * u * t * t * p2.x + t * t * t * p3.x,
		y: u * u * u * p0.y + 3 * u * u * t * p1.y + 3 * u * t * t * p2.y + t * t * t * p3.y,
	};
}
/** The point d px along the curve from its start, or from its end; flattened into 24 steps, close enough to reserve room. */
export function along(c: Curve, d: number, fromEnd = false): Pt {
	const pts = Array.from({ length: 25 }, (_, i) => pointAt(c, i / 24));
	const steps = pts.slice(1).map((p, i) => Math.hypot(p.x - pts[i]!.x, p.y - pts[i]!.y));
	const len = steps.reduce((s, n) => s + n, 0);
	let want = clamp(fromEnd ? len - d : d, 0, len);
	for (let i = 0; i < steps.length; i++) {
		if (want <= steps[i]! || i === steps.length - 1) {
			const f = steps[i]! ? Math.min(1, want / steps[i]!) : 0;
			return { x: pts[i]!.x + (pts[i + 1]!.x - pts[i]!.x) * f, y: pts[i]!.y + (pts[i + 1]!.y - pts[i]!.y) * f };
		}
		want -= steps[i]!;
	}
	return pts[24]!;
}
export function curve(r: Route): Curve {
	const { a, b } = r;
	const k = r.bridge
		? arch(r)
		: clamp(0.5 * Math.abs(r.vertical ? b.y - a.y : b.x - a.x), 110, 280);
	// A short run is a straight line: an S over so little cable reads as a kink.
	if (!r.bridge && Math.hypot(b.x - a.x, b.y - a.y) < STRAIGHT)
		return [a, { x: a.x + (b.x - a.x) / 3, y: a.y + (b.y - a.y) / 3 }, { x: a.x + (2 * (b.x - a.x)) / 3, y: a.y + (2 * (b.y - a.y)) / 3 }, b];
	const s = r.down ? 1 : -1;
	const sb = r.bridge ? s : -s;
	return r.vertical
		? [a, { x: a.x, y: a.y + s * k }, { x: b.x, y: b.y + sb * k }, b]
		: [a, { x: a.x + s * k, y: a.y }, { x: b.x + sb * k, y: b.y }, b];
}

const n1 = (n: number) => String(Math.round(n * 10) / 10);
export function pathD(c: Curve): string {
	const p = (q: Pt) => n1(q.x) + " " + n1(q.y);
	return "M" + p(c[0]) + "C" + p(c[1]) + " " + p(c[2]) + " " + p(c[3]);
}

/** Degrees for the ferrules: the direction the cable leaves a, and the direction it enters b. */
export function exits(c: Curve): [number, number] {
	const deg = (p: Pt, q: Pt) => Math.round((Math.atan2(q.y - p.y, q.x - p.x) * 180) / Math.PI);
	return [deg(c[0], c[1]), deg(c[2], c[3])];
}

export type Sleeve = { x: number; y: number; vertical: boolean; side: 1 | -1 };
const T = [0.5, 0.42, 0.58, 0.34, 0.66, 0.26, 0.74, 0.18, 0.82, 0.1, 0.9];

/** A free spot for a label of w x h on the cable: its middle first, then outward. */
export function placeSleeve(
	c: Curve,
	w: number,
	h: number,
	side: 1 | -1,
	boxes: Pt[],
	taken: Rect[],
	within?: Rect,
): Sleeve | null {
	const walls = boxes.map((p) => housing(p, 6));
	const pads = taken.map((r) => ({ x: r.x - 8, y: r.y - 8, w: r.w + 16, h: r.h + 16 }));
	for (const t of T) {
		const u = 1 - t;
		const at = (f: (p: Pt) => number) =>
			u * u * u * f(c[0]) + 3 * u * u * t * f(c[1]) + 3 * u * t * t * f(c[2]) + t * t * t * f(c[3]);
		const px = at((p) => p.x);
		const py = at((p) => p.y);
		const d = (f: (p: Pt) => number) =>
			3 * u * u * (f(c[1]) - f(c[0])) + 6 * u * t * (f(c[2]) - f(c[1])) + 3 * t * t * (f(c[3]) - f(c[2]));
		const vertical = Math.abs(d((p) => p.y)) > Math.abs(d((p) => p.x));
		const x = vertical ? px + side * (12 + w / 2) : px;
		const y = vertical ? py : py - 12 - h / 2;
		const r = { x: x - w / 2, y: y - h / 2, w, h };
		if (within && (r.x < within.x || r.y < within.y || r.x + r.w > within.x + within.w || r.y + r.h > within.y + within.h)) continue;
		if (!walls.some((q) => hit(r, q)) && !pads.some((q) => hit(r, q))) return { x, y, vertical, side };
	}
	return null;
}

/** Unanswered asks per direction, key "from\u0000to". */
export function pendingAsks(
	traffic: Pick<LayoutTraffic, "id" | "from" | "to" | "expects_reply" | "reply_to">[],
): Map<string, number> {
	const answered = new Set(traffic.map((t) => t.reply_to).filter(Boolean));
	const out = new Map<string, number>();
	for (const t of traffic) {
		if (!t.expects_reply || t.reply_to || answered.has(t.id)) continue;
		const k = t.from + "\u0000" + t.to;
		out.set(k, (out.get(k) ?? 0) + 1);
	}
	return out;
}
