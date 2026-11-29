// Pure board layout and cable bundling. No React and no imports, so it runs under
// node --test directly.

export type Kind = "ask" | "reply" | "send";
export type Pt = { x: number; y: number };
export interface LayoutSession {
	id: string;
	parent?: string;
	reportsTo?: string;
	harness?: string;
}
/** The lead of a session: reportsTo when it names a session of the snapshot, else parent when it does, else none. */
export function leadOf(s: Pick<LayoutSession, "id" | "parent" | "reportsTo">, ids: Set<string>): string | undefined {
	for (const id of [s.reportsTo, s.parent]) if (id && id !== s.id && ids.has(id)) return id;
	return undefined;
}
/** Session id to the id of its lead, for the sessions that have one. */
export function leads(sessions: LayoutSession[]): Map<string, string> {
	const ids = new Set(sessions.map((s) => s.id));
	const out = new Map<string, string>();
	for (const s of sessions) {
		const l = leadOf(s, ids);
		if (l) out.set(s.id, l);
	}
	return out;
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
export const NODE_H = 104;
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
	{ id: "teams", label: "Teams", hint: "Who leads whom: leads above the agents that report to them or that they spawned." },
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
const lean = (m: Map<string, Pt>, room = ROOM) => {
	const { w, h } = extent(m);
	// A box the free rectangle cannot hold at the Fit floor loses to any that it can.
	const over = Math.max(w / room.w, h / room.h);
	return Math.abs(Math.log(w / h / ASPECT)) + (over > 1.001 ? 10 * over : 0);
};
/** Spacing never makes a box bigger than the free rectangle of a 1440 x 900 window holds at the Fit floor of 0.86. */
const ROOM = { w: 1646, h: 700 };
/** A copy spaced out towards ASPECT: rows move apart when it is too wide (up to 1.5x), columns when too tall (up to 1.3x). */
function spaced(m: Map<string, Pt>, room = ROOM): Map<string, Pt> {
	const out = new Map([...m].map(([id, p]) => [id, { ...p }] as const));
	if (out.size < 2) return out;
	const { w, h } = extent(out);
	const tall = w / h > ASPECT;
	const axis = tall ? "y" : "x";
	const [now, box, want] = tall ? [h - NODE_H, NODE_H, w / ASPECT] : [w - NODE_W, NODE_W, h * ASPECT];
	if (now <= 0) return out;
	const k = clamp((want - box) / now, 1, Math.min(tall ? 1.5 : 1.3, Math.max(1, ((tall ? room.h : room.w) - box) / now)));
	const vs = [...out.values()];
	const mid = (Math.min(...vs.map((p) => p[axis])) + Math.max(...vs.map((p) => p[axis]))) / 2;
	for (const p of vs) (p as Pt)[axis] = mid + (p[axis] - mid) * k;
	return out;
}
/** The candidate whose spaced-out box is nearest ASPECT (the first of equals), spaced out, and its index. */
function nearest(candidates: Map<string, Pt>[], room = ROOM): [Map<string, Pt>, number] {
	let best = spaced(candidates[0]!, room);
	let at = 0;
	let gap = lean(best, room);
	candidates.forEach((c, i) => {
		const s = spaced(c, room);
		const g = lean(s, room);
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
	const kids = new Map<string, string[]>();
	const hasParent = new Set<string>();
	for (const [id, lead] of leads(sessions)) {
		hasParent.add(id);
		(kids.get(lead) ?? kids.set(lead, []).get(lead)!).push(id);
	}
	for (const l of kids.values()) l.sort(cmp);
	type T = { id: string; kids: T[] };
	const done = new Set<string>();
	// A node already placed (a cycle) is skipped, so every cycle member becomes a root once.
	const grow = (id: string): T => {
		done.add(id);
		const t: T = { id, kids: [] };
		for (const k of kids.get(id) ?? []) if (!done.has(k)) t.kids.push(grow(k));
		return t;
	};
	const sorted = [...kids.keys()].sort(cmp);
	const roots = sorted.filter((id) => !hasParent.has(id)).map(grow);
	for (const id of sorted) if (!done.has(id)) roots.push(grow(id));
	const count = (t: T): number => 1 + t.kids.reduce((n, k) => n + count(k), 0);
	const size = new Map(roots.map((t) => [t, count(t)]));
	roots.sort((p, q) => size.get(q)! - size.get(p)! || cmp(p.id, q.id));
	const pitch = NODE_W + 40;
	// A wide tree wraps: the children of a node (and the roots) fill lines of at most cap slots, one line under the other.
	type Shape = { w: number; rows: number; lines: T[][] };
	const wrap = (list: T[], cap: number, gap: number): T[][] => {
		const lines: T[][] = [];
		let w = 0;
		for (const t of list) {
			const need = width(t, cap) + (lines.at(-1)?.length ? gap : 0);
			if (!lines.length || w + need > cap) (lines.push([t]), (w = width(t, cap)));
			else (lines.at(-1)!.push(t), (w += need));
		}
		return lines;
	};
	let memo = new Map<T, Shape>();
	const shape = (t: T, cap: number): Shape => {
		let s = memo.get(t);
		if (!s) {
			const lines = wrap(t.kids, cap, 0);
			const w = Math.max(1, ...lines.map((l) => l.reduce((n, k) => n + width(k, cap), 0)));
			const rows = 1 + lines.reduce((n, l) => n + Math.max(...l.map((k) => shape(k, cap).rows)), 0);
			memo.set(t, (s = { w, rows, lines }));
		}
		return s;
	};
	const width = (t: T, cap: number) => shape(t, cap).w;
	const put = (t: T, start: number, depth: number, cap: number, to: Map<string, Pt>) => {
		const s = shape(t, cap);
		to.set(t.id, { x: (start + s.w / 2) * pitch, y: depth * ROW });
		let row = depth + 1;
		for (const l of s.lines) {
			let x = start + (s.w - l.reduce((n, k) => n + width(k, cap), 0)) / 2;
			for (const k of l) (put(k, x, row, cap, to), (x += width(k, cap)));
			row += Math.max(...l.map((k) => shape(k, cap).rows));
		}
	};
	const rest = byTraffic(sessions.map((s) => s.id).filter((id) => !hasParent.has(id) && !kids.has(id)), links);
	const options: Map<string, Pt>[] = [];
	const total = roots.reduce((n, t) => n + width(t, 99) + 1, 0);
	for (let cap = 1; cap <= Math.min(24, Math.max(1, total)); cap++) {
		memo = new Map();
		const tree = new Map<string, Pt>();
		let row = 0;
		for (const l of wrap(roots, cap, 1)) {
			const lw = l.reduce((n, t) => n + width(t, cap) + 1, -1);
			let x = (Math.min(cap, total) - lw) / 2;
			for (const t of l) (put(t, x, row, cap, tree), (x += width(t, cap) + 1));
			row += Math.max(...l.map((t) => shape(t, cap).rows));
		}
		centreX(tree);
		// Agents with neither parent nor child follow below, in rows of their own.
		for (let per = 1; per <= Math.max(1, Math.min(6, rest.length)); per++) {
			const c = new Map([...tree].map(([id, p]) => [id, { ...p }] as const));
			agents(rest, below(c), c, rest.length ? per : undefined);
			options.push(c);
		}
	}
	// Long cables arch past the top and bottom rows and Fit counts them, so with cables the rows are not spaced to the full height (CLEAR and Fit's 8px pad, at both ends).
	const room = links.length ? { w: ROOM.w, h: ROOM.h - 2 * (CLEAR + 8) } : ROOM;
	for (const [id, p] of nearest(options, room)[0]) out.set(id, p);
}

/** A rack: the frame of one harness, a faceplate on top and its housings stacked under it, at most three to a column. */
export const RACK_PAD = 12;
/** Between the columns of one rack. */
export const RACK_GAP = 48;
/** Between two housings in a column. */
export const UNIT_GAP = 34;
/** The faceplate: badge, name, count and the three small counts. */
export const PLATE_H = 56;
/** How far past the racks a cable arches, above or below the room; Fit and the plan count it as room. */
const ARCH = 14;
/** Space between the racks, where cables run. */
export const GUTTER = 56;
/** Space between two rows of racks. */
export const SHELF = 32;
const RACK_TOP = PLATE_H + 8;
const RACK_BASE = 10;
const PER_COLUMN = 3;
/** The free rectangle of a 1440 x 900 window at zoom 1. */
const FREE = { w: 1416, h: 604 };
const rackW = (cols: number) => 2 * RACK_PAD + cols * NODE_W + (cols - 1) * RACK_GAP;
const rackH = (units: number) => RACK_TOP + units * NODE_H + (units - 1) * UNIT_GAP + RACK_BASE;
export interface Rack {
	key: string;
	/** "unknown" for agents without a harness */
	label: string;
	count: number;
	/** In column order, top to bottom */
	ids: string[];
	/** The same ids, a list per column */
	columns: string[][];
	/** Top-left of the frame (the faceplate is its top PLATE_H rows) */
	slot: Pt;
	w: number;
	h: number;
	cols: number;
	/** Which row of racks it stands in */
	row: number;
}
/** The racks of the Harness layout and where each housing stands (top-left). Largest harness first; racks wrap to a second row when the free rectangle is better filled that way. */
function rackPlan(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[]): { racks: Rack[]; at: Map<string, Pt> } {
	const groups = new Map<string, string[]>();
	for (const s of sessions) {
		const h = s.harness || "agent";
		(groups.get(h) ?? groups.set(h, []).get(h)!).push(s.id);
	}
	const order = [...groups].sort((p, q) => q[1].length - p[1].length || cmp(p[0], q[0]));
	const racks: Rack[] = [];
	const columns = new Map<Rack, string[][]>();
	for (const [h, ids] of order) {
		const ordered = byTraffic(ids, links);
		const cols = Math.ceil(ordered.length / PER_COLUMN);
		const cs: string[][] = [];
		for (let c = 0, at = 0; c < cols; c++) {
			const n = Math.floor(ordered.length / cols) + (c < ordered.length % cols ? 1 : 0);
			cs.push(ordered.slice(at, (at += n)));
		}
		const rack: Rack = {
			key: ordered[0]!,
			label: h === "agent" ? "unknown" : h,
			count: ordered.length,
			ids: cs.flat(),
			columns: cs,
			slot: { x: 0, y: 0 },
			w: rackW(cols),
			h: rackH(cs[0]!.length),
			cols,
			row: 0,
		};
		racks.push(rack);
		columns.set(rack, cs);
	}
	// Rows of racks of at most maxW wide, in order; the width that fills the free rectangle best wins.
	const shelve = (maxW: number) => {
		const rows: Rack[][] = [];
		let used = 0;
		for (const r of racks) {
			if (!rows.length || used + GUTTER + r.w > maxW) (rows.push([r]), (used = r.w));
			else (rows.at(-1)!.push(r), (used += GUTTER + r.w));
		}
		const wide = rows.map((row) => row.reduce((n, r) => n + r.w, 0) + GUTTER * (row.length - 1));
		const tall = rows.map((row) => Math.max(...row.map((r) => r.h)));
		return { rows, wide, w: Math.max(...wide), h: tall.reduce((n, v) => n + v, 0) + SHELF * (rows.length - 1), tall };
	};
	const widths = new Set<number>();
	for (let i = 0; i < racks.length; i++) {
		let w = -GUTTER;
		for (let j = i; j < racks.length; j++) widths.add((w += GUTTER + racks[j]!.w));
	}
	let best: ReturnType<typeof shelve> | null = null;
	let bestScore = [-Infinity, -Infinity];
	for (const maxW of [...widths].sort((x, y) => x - y)) {
		const c = shelve(maxW);
		const score = [Math.min(1.25, FREE.w / c.w, FREE.h / (c.h + 2 * (ARCH + 5))), -Math.abs(Math.log(c.w / c.h / ASPECT))];
		if (score[0]! > bestScore[0]! + 1e-9 || (Math.abs(score[0]! - bestScore[0]!) <= 1e-9 && score[1]! > bestScore[1]! + 1e-9)) (best = c), (bestScore = score);
	}
	const at = new Map<string, Pt>();
	if (!best) return { racks, at };
	let y = -best.h / 2;
	best.rows.forEach((row, i) => {
		let x = -best!.wide[i]! / 2;
		for (const r of row) {
			r.slot = { x, y };
			r.row = i;
			columns.get(r)!.forEach((ids, c) =>
				ids.forEach((id, k) => at.set(id, { x: x + RACK_PAD + c * (NODE_W + RACK_GAP), y: y + RACK_TOP + k * (NODE_H + UNIT_GAP) })),
			);
			x += r.w + GUTTER;
		}
		y += best!.tall[i]! + SHELF;
	});
	return { racks, at };
}
function harness(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[], out: Map<string, Pt>) {
	// arrange() turns centres into corners
	for (const [id, p] of rackPlan(sessions, links).at) out.set(id, { x: p.x + NODE_W / 2, y: p.y + NODE_H / 2 });
}
/** Harness layout only: the racks, one per harness. (Once a plate above each column; a rack carries it as its faceplate.) */
export function harnessPlates(sessions: LayoutSession[], links: Pick<Cable, "a" | "b">[]): Rack[] {
	const { racks } = rackPlan(sessions, links);
	const at = new Map(arrange(sessions, links, "harness"));
	// slots are the frame's top-left in the same rounding as the housings
	return racks.map((r) => {
		const first = at.get(r.ids[0]!)!;
		return { ...r, slot: { x: first.x - RACK_PAD, y: first.y - RACK_TOP } };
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
	/** Both control points, when the route sets them itself (racks). */
	ctl?: [Pt, Pt];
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
			? Math.max(...all.map((p) => p.y)) + NODE_H + CLEAR
			: Math.min(...all.map((p) => p.y)) - CLEAR;
		best.k = Math.max(arch(best), (best.down ? edge - mid : mid - edge) / 0.75);
		// With the jacks at different heights the peak leaves the middle: nudge k until the curve itself reaches the edge.
		const sign = best.down ? 1 : -1;
		for (let i = 0; i < 3; i++) {
			const peak = Math.max(...Array.from({ length: 25 }, (_, j) => sign * pointAt(curve(best), j / 24).y));
			best.k += (sign * edge - peak) / 0.75;
		}
		best.k = Math.max(best.k, 60);
	}
	return best;
}
/** Where a housing stands in its rack. */
export type Seat = { rack: Rack; col: number; row: number };
export function seats(racks: Rack[]): Map<string, Seat> {
	const out = new Map<string, Seat>();
	for (const rack of racks) rack.columns.forEach((ids, col) => ids.forEach((id, row) => out.set(id, { rack, col, row })));
	return out;
}
/**
 * Jacks for a cable in the Harness layout, from where each housing sits in its rack. Housings of one rack and of racks
 * side by side meet through the gap between them; every other cable leaves by a side jack, rises through the gutter and
 * arches outside the room. The kind of route follows the seats, so it stays the same while housings glide to them.
 */
export function rackRoute(from: Pt | undefined, to: Pt | undefined, A: Seat | undefined, B: Seat | undefined, racks: Rack[]): Route | null {
	if (!from || !to || !A || !B) return null;
	const same = A.rack === B.rack;
	const sign = (side: Side) => (side === "right" ? 1 : -1);
	// Facing sides, a gentle S through the gap.
	const through = (l: Side, r: Side, leftward: boolean): Route => {
		const a = port(from, leftward ? r : l),
			b = port(to, leftward ? l : r);
		const mx = (a.x + b.x) / 2;
		return { a, b, vertical: false, down: true, side: 1, bridge: false, ctl: [{ x: mx, y: a.y }, { x: mx, y: b.y }] };
	};
	if (same && A.col === B.col && Math.abs(A.row - B.row) === 1) {
		const down = A.row < B.row;
		return { a: port(from, down ? "bottom" : "top"), b: port(to, down ? "top" : "bottom"), vertical: true, down, side: 1, bridge: false };
	}
	if (same && Math.abs(A.col - B.col) === 1) return through("right", "left", A.col > B.col);
	const left = (same ? A.col < B.col : A.rack.slot.x < B.rack.slot.x) ? 1 : -1; // which way B lies from A
	if (!same && A.rack.row === B.rack.row) {
		const row = racks.filter((r) => r.row === A.rack.row).sort((p, q) => p.slot.x - q.slot.x);
		const [l, r] = left > 0 ? [A, B] : [B, A];
		if (row.indexOf(r.rack) - row.indexOf(l.rack) === 1 && l.col === l.rack.cols - 1 && r.col === 0) return through("right", "left", left < 0);
	}
	// Out by a side jack that is not hemmed in by another column of its own rack.
	const out = (u: Seat, towards: number): Side =>
		towards >= 0 ? (u.col === u.rack.cols - 1 ? "right" : "left") : u.col === 0 ? "left" : "right";
	const sa = out(A, left),
		sb = out(B, -left);
	const a = port(from, sa),
		b = port(to, sb);
	if (same && A.col === B.col) {
		// Skipping a housing in the same column: round the outer side.
		const k = 64 * sign(sa);
		return { a, b: port(to, sa), vertical: false, down: true, side: sign(sa), bridge: true, ctl: [{ x: a.x + k, y: a.y }, { x: port(to, sa).x + k, y: port(to, sa).y }] };
	}
	const top = Math.min(...racks.map((r) => r.slot.y)) - ARCH;
	const bottom = Math.max(...racks.map((r) => r.slot.y + r.h)) + ARCH;
	const mid = (A.rack.slot.y + A.rack.h / 2 + B.rack.slot.y + B.rack.h / 2) / 2;
	const up = mid < (top + bottom) / 2;
	const peak = up ? top : bottom;
	const y = (8 * peak - a.y - b.y) / 6;
	return { a, b, vertical: false, down: !up, side: sign(sa), bridge: true, ctl: [{ x: a.x + 50 * sign(sa), y }, { x: b.x + 50 * sign(sb), y }] };
}
function bounds(a: Pt, b: Pt, pad: number): Rect {
	const x = Math.min(a.x, b.x) - pad;
	const y = Math.min(a.y, b.y) - pad;
	return { x, y, w: Math.max(a.x, b.x) + pad - x, h: Math.max(a.y, b.y) + pad - y };
}
/** How far a cable that goes around the whole cluster keeps from its nearest row of housings. */
const CLEAR = 24;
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
/** The length of a curve, flattened into 24 steps. */
export function curveLength(c: Curve): number {
	let len = 0;
	let p = c[0];
	for (let i = 1; i <= 24; i++) {
		const q = pointAt(c, i / 24);
		len += Math.hypot(q.x - p.x, q.y - p.y);
		p = q;
	}
	return len;
}
export function curve(r: Route): Curve {
	const { a, b } = r;
	if (r.ctl) return [a, r.ctl[0], r.ctl[1], b];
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

/** In and out: a reflow starts gently instead of collapsing in its first frames (the glide's easing, also the camera's). */
export const glideEase = (t: number) => (t < 0.5 ? 8 * t * t * t * t : 1 - Math.pow(-2 * t + 2, 4) / 2);

/** How much of a glide one housing's own trip takes. */
const TRIP = 0.3;
/** Sideways pull of a housing's arc, tried in turn. */
const BOWS = [0, 110, -110];
/** A housing in flight is drawn at this scale (style.css, `data-floating`), so the planner counts overlaps at that size. */
export const FLY = 0.92;
/** Plans tried per glide (the first by distance, the rest in fixed shuffles). */
const RESTARTS = 4;
/** The most pairs of housings allowed to overlap at any moment of a glide. */
export const GLIDE_OVERLAP = 2;
/**
 * The paths housings take when the layout changes. Each housing has its own lane: it arcs away from the middle of the
 * board instead of cutting through it, and starts as early as the housings already under way leave room for: the ones whose
 * places it needs leave first, so at most GLIDE_OVERLAP pairs overlap in any moment when the layout allows it.
 * Returns the positions at t in [0, 1] of the whole glide.
 */
export function glidePlan(from: Map<string, Pt>, to: Map<string, Pt>): (t: number) => Map<string, Pt> {
	const movers = [...to.keys()].filter((id) => from.has(id) && !same(from.get(id)!, to.get(id)!)).sort(cmp);
	// A margin of 4px: between two samples a quick housing is further along than the sample shows.
	const rect = (p: Pt): Rect => ({ x: p.x + (NODE_W * (1 - FLY)) / 2 - 4, y: p.y + (NODE_H * (1 - FLY)) / 2 - 4, w: NODE_W * FLY + 8, h: NODE_H * FLY + 8 });
	// Order: a housing goes once nothing stands where it is going; in a swap or a ring, the shortest way first.
	const now = new Map<string, Pt>([...to].map(([id, p]) => [id, from.get(id) ?? p] as const));
	const order: string[] = [];
	for (const left = new Set(movers); left.size; ) {
		let ready = [...left].filter((id) => ![...now].some(([o, p]) => o !== id && hit(rect(p), rect(to.get(id)!))));
		if (!ready.length) {
			const dist = (id: string) => Math.hypot(to.get(id)!.x - now.get(id)!.x, to.get(id)!.y - now.get(id)!.y);
			ready = [[...left].sort((x, y) => dist(x) - dist(y) || cmp(x, y))[0]!];
		}
		// A housing with a long way to go starts before one with a short way.
		const way = (id: string) => Math.hypot(to.get(id)!.x - from.get(id)!.x, to.get(id)!.y - from.get(id)!.y);
		for (const id of ready.sort((x, y) => way(y) - way(x) || cmp(x, y))) (order.push(id), left.delete(id), now.set(id, to.get(id)!));
	}
	const all = [...to.values()];
	const centre = { x: mean(all.map((p) => p.x)), y: mean(all.map((p) => p.y)) };
	let ctl = new Map<string, Pt>();
	order.forEach((id, rank) => {
		const p = from.get(id)!,
			q = to.get(id)!;
		const m = { x: (p.x + q.x) / 2, y: (p.y + q.y) / 2 };
		const out = Math.hypot(m.x - centre.x, m.y - centre.y) || 1;
		const bow = clamp(0.25 * Math.hypot(q.x - p.x, q.y - p.y), 30, 110) + 18 * (rank % 3);
		ctl.set(id, { x: m.x + ((m.x - centre.x) / out) * bow, y: m.y + ((m.y - centre.y) / out) * bow });
	});
	const trip = (id: string, local: number): Pt => {
		const e = glideEase(clamp(local, 0, 1)),
			u = 1 - e,
			p = from.get(id)!,
			q = to.get(id)!,
			c = ctl.get(id)!;
		return { x: u * u * p.x + 2 * u * e * c.x + e * e * q.x, y: u * u * p.y + 2 * u * e * c.y + e * e * q.y };
	};
	// Starts: each housing in turn takes the start and arc at which the overlaps stay within the allowance.
	const K = 96; // the quart ease moves a housing far between two samples
	const ks = Array.from({ length: K + 1 }, (_, k) => k / K);
	const ids = [...to.keys()];
	const ctl0 = new Map(ctl);
	let start = new Map<string, number>();
	const where = (id: string, k: number): Pt => (start.has(id) ? trip(id, (ks[k]! - start.get(id)!) / TRIP) : from.get(id) ?? to.get(id)!);
	const solve = (seq: string[]) => {
		start = new Map();
		for (const [id, c] of ctl0) ctl.set(id, c);
		// Later passes place each housing again among the final trips of the others.
		for (const id of seq) {
			const others = ids.filter((o) => o !== id);
			const there = ks.map((_, k) => others.map((o) => rect(where(o, k))));
			const base = there.map((rs) => {
				let n = 0;
				for (let a = 0; a < rs.length; a++) for (let b = a + 1; b < rs.length; b++) if (hit(rs[a]!, rs[b]!)) n++;
				return n;
			});
			const grid = Math.round((1 - TRIP) / 0.02);
			const p = from.get(id)!,
				q = to.get(id)!;
			const m = { x: (p.x + q.x) / 2, y: (p.y + q.y) / 2 };
			const len = Math.hypot(q.x - p.x, q.y - p.y) || 1;
			const n = { x: -(q.y - p.y) / len, y: (q.x - p.x) / len };
			// Fewest moments over the allowance first, then the fewest pairs at the worst moment, then the least overlap overall, then the gentlest arc.
			let best = Infinity;
			let at = 0;
			let arc: Pt = ctl.get(id)!;
			for (const bow of BOWS) {
				ctl.set(id, { x: m.x + n.x * bow, y: m.y + n.y * bow });
				for (let g = 0; g <= grid; g++) {
					const s0 = (g / grid) * (1 - TRIP);
					let worst = 0;
					let total = 0;
					let excess = 0;
					for (let k = 0; k <= K; k++) {
						const mine = rect(trip(id, (ks[k]! - s0) / TRIP));
						let c = base[k]!;
						for (const o of there[k]!) if (hit(mine, o)) c++;
						worst = Math.max(worst, c);
						excess += Math.max(0, c - GLIDE_OVERLAP);
						total += c;
					}
					const cost = excess * 1e6 + worst * 1e4 + total + Math.abs(bow) * 0.01;
					if (cost < best - 1e-9) (best = cost), (at = s0), (arc = ctl.get(id)!);
				}
			}
			ctl.set(id, arc);
			start.set(id, at);
		}
		let cost = 0;
		for (let k = 0; k <= K; k++) {
			const rs = ids.map((o) => rect(where(o, k)));
			let c = 0;
			for (let a = 0; a < rs.length; a++) for (let b = a + 1; b < rs.length; b++) if (hit(rs[a]!, rs[b]!)) c++;
			cost += Math.max(0, c - GLIDE_OVERLAP) * 1e6 + c * c;
		}
		return { cost, start, ctl: new Map(ctl) };
	};
	// The longest trips first, then a few fixed reshuffles of that order: the plan with the fewest overlaps wins.
	const shuffles = [order];
	for (let r = 1, seed = 7; r < RESTARTS; r++) {
		const a = [...order];
		for (let x = a.length - 1; x > 0; x--) {
			seed = (seed * 1103515245 + 12345) % 2147483648;
			const y = seed % (x + 1);
			[a[x], a[y]] = [a[y]!, a[x]!];
		}
		shuffles.push(a);
	}
	const best = shuffles.map((seq) => solve([...seq, ...seq])).reduce((a, b) => (b.cost < a.cost ? b : a));
	start = best.start;
	ctl = best.ctl;
	return (t) => {
		const out = new Map(to);
		for (const id of movers) out.set(id, trip(id, (t - start.get(id)!) / TRIP));
		return out;
	};
}
