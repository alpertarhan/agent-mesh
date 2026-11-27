// Pure board layout and cable bundling. No React and no imports, so it runs under
// node --test directly.

export type Kind = "ask" | "reply" | "send";
export type Pt = { x: number; y: number };
export interface LayoutSession {
	id: string;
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
export const NODE_H = 78;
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

/**
 * Deterministic radial layout. The most connected agent sits in the centre, its
 * partners on an ellipse around it, everyone else who has traffic on a wider one,
 * and agents without traffic in rows below. Depends only on ids and links, never
 * on input order.
 */
export function arrange(
	sessions: LayoutSession[],
	links: Pick<Cable, "a" | "b">[],
): Map<string, Pt> {
	const pos = new Map<string, Pt>();
	const degree = new Map<string, number>();
	const near = new Map<string, Set<string>>();
	const rank = (x: string, y: string) =>
		(degree.get(y) ?? 0) - (degree.get(x) ?? 0) || (x < y ? -1 : 1);
	for (const { a, b } of links) {
		if (a === b) continue;
		degree.set(a, (degree.get(a) ?? 0) + 1);
		degree.set(b, (degree.get(b) ?? 0) + 1);
		if (!near.has(a)) near.set(a, new Set());
		if (!near.has(b)) near.set(b, new Set());
		near.get(a)!.add(b);
		near.get(b)!.add(a);
	}
	let floor = 0;
	if (near.size) {
		const [root] = [...near.keys()].sort(rank);
		pos.set(root, { x: 0, y: 0 });
		const reached = new Map<string, string>(); // agent -> the ring member that reached it
		const levels: string[][] = [];
		let frontier = [root];
		while (frontier.length) {
			const ring: string[] = [];
			for (const id of frontier)
				for (const p of [...near.get(id)!].sort(rank))
					if (p !== root && !reached.has(p)) {
						reached.set(p, id);
						ring.push(p);
					}
			if (!ring.length) break;
			levels.push(ring);
			frontier = ring;
		}
		// Agents wired only among themselves share the outermost ellipse.
		const rest = [...near.keys()].filter((id) => id !== root && !reached.has(id)).sort(rank);
		if (rest.length) {
			if (levels.length) levels.at(-1)!.push(...rest);
			else levels.push(rest);
		}
		const angle = new Map<string, number>([[root, -Math.PI / 2]]);
		let radius = 0;
		for (const ring of levels) {
			// Partners stay in the sector of the agent that reached them, so few cables cross.
			ring.sort(
				(x, y) =>
					(angle.get(reached.get(x) ?? root) ?? Math.PI) -
						(angle.get(reached.get(y) ?? root) ?? Math.PI) || rank(x, y),
			);
			const step = (Math.PI * 2) / ring.length;
			radius = Math.max(radius + 260, 44 * ring.length);
			ring.forEach((id, i) => {
				const ang = -Math.PI / 2 + step / 2 + i * step;
				angle.set(id, ang);
				pos.set(id, {
					x: Math.round(Math.cos(ang) * radius),
					y: Math.round(Math.sin(ang) * radius * 0.62),
				});
			});
		}
		floor = radius * 0.62 + NODE_H + 110;
	}
	const idle = sessions.map((s) => s.id).filter((id) => !pos.has(id)).sort();
	// Wide rather than tall: the board is a landscape.
	const cols = Math.min(6, Math.max(1, Math.ceil(Math.sqrt(idle.length * 1.8))));
	idle.forEach((id, i) =>
		pos.set(id, {
			x: Math.round((i % cols - (cols - 1) / 2) * (NODE_W + 90)),
			y: floor + Math.floor(i / cols) * (NODE_H + 60),
		}),
	);
	for (const p of pos.values()) {
		p.x -= NODE_W / 2;
		p.y -= NODE_H / 2;
	}
	return pos;
}
