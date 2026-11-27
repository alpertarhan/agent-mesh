// Pure layout and traffic bundling for the mesh map. No React, no model.ts import,
// so it runs under node --test directly.

export interface LayoutSession {
	id: string;
	parent?: string | null;
}
export interface LayoutTraffic {
	id: string;
	from: string;
	to: string;
	at: unknown;
	reply_to?: string | null;
	expects_reply?: boolean | null;
}

export const COL_W = 300;
export const ROW_H = 96;

export interface Forest {
	pos: Map<string, { x: number; y: number }>;
	/** every true parent edge whose parent is present; cycles included, self-parents excluded */
	edges: { from: string; to: string }[];
}

/** Deterministic: depends only on the ids and parent links, never on activity or order. */
export function layoutForest(sessions: LayoutSession[]): Forest {
	const parent = new Map<string, string | null>();
	for (const s of sessions)
		if (!parent.has(s.id)) parent.set(s.id, s.parent ?? null);
	const ids = [...parent.keys()].sort();
	const edges: Forest["edges"] = [];
	const kids = new Map<string, string[]>();
	for (const id of ids) {
		const p = parent.get(id);
		if (p && p !== id && parent.has(p)) {
			edges.push({ from: p, to: id });
			(kids.get(p) ?? kids.set(p, []).get(p)!).push(id);
		}
	}
	const pos = new Map<string, { x: number; y: number }>();
	let row = 0;
	const place = (id: string, depth: number): number => {
		pos.set(id, { x: depth * COL_W, y: 0 }); // reserve: guards against cycles
		const ys = (kids.get(id) ?? [])
			.filter((k) => !pos.has(k))
			.map((k) => place(k, depth + 1));
		const y = ys.length ? (ys[0]! + ys[ys.length - 1]!) / 2 : row++;
		pos.get(id)!.y = y;
		return y;
	};
	// independent roots first (parent absent or none), then whatever a cycle left unreached
	const isRoot = (id: string) => {
		const p = parent.get(id);
		return !p || p === id || !parent.has(p);
	};
	for (const id of ids) if (isRoot(id) && kids.has(id)) place(id, 0);
	// Unrelated stations have no hierarchy: pack them in reading order.
	const singles = ids.filter((id) => isRoot(id) && !kids.has(id));
	const columns = Math.min(3, Math.ceil(Math.sqrt(singles.length)));
	singles.forEach((id, i) =>
		pos.set(id, { x: (i % columns) * COL_W, y: row + Math.floor(i / columns) }),
	);
	if (columns) row += Math.ceil(singles.length / columns);
	for (const id of ids) if (!pos.has(id)) place(id, 0);
	for (const p of pos.values()) p.y *= ROW_H;
	return { pos, edges };
}

export type Kind = "ask" | "reply" | "send";
export interface Bundle {
	key: string;
	from: string;
	to: string;
	kind: Kind;
	count: number;
	latestId: string;
	latestAt: number;
	ids: string[];
}

export const kindOf = (t: LayoutTraffic): Kind =>
	t.reply_to ? "reply" : t.expects_reply ? "ask" : "send";

export function toMs(at: unknown): number {
	const n = typeof at === "number" ? at : Number(at);
	if (Number.isFinite(n) && at !== "" && at !== null) return n;
	const d = Date.parse(String(at));
	return Number.isFinite(d) ? d : 0;
}

export const bundleKey = (from: string, to: string) => from + "\u0000" + to;

/** Bundles per directed pair among known sessions; only the newest scanLimit rows are read, newest maxBundles kept. */
export function bundleTraffic(
	traffic: LayoutTraffic[],
	known: Set<string>,
	maxBundles = 48,
	scanLimit = 500,
) {
	const rows = traffic
		.map((t, i) => ({ t, i, at: toMs(t.at) }))
		.sort((a, b) => b.at - a.at || b.i - a.i)
		.slice(0, scanLimit);
	const map = new Map<string, Bundle>();
	let hidden = 0;
	for (const { t, at } of rows) {
		if (!known.has(t.from) || !known.has(t.to) || t.from === t.to) {
			hidden++;
			continue;
		}
		const key = bundleKey(t.from, t.to);
		const b = map.get(key);
		if (b) {
			b.count++;
			b.ids.push(t.id);
		} else
			map.set(key, {
				key,
				from: t.from,
				to: t.to,
				kind: kindOf(t),
				count: 1,
				latestId: t.id,
				latestAt: at,
				ids: [t.id],
			});
	}
	const all = [...map.values()]; // already newest-first by insertion
	return {
		bundles: all.slice(0, maxBundles),
		omitted: Math.max(0, all.length - maxBundles),
		hidden,
	};
}
