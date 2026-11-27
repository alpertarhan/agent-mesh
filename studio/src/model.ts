export type Session = {
	id: string;
	name?: string;
	harness?: string;
	parent?: string;
	depth?: number;
	live: boolean;
	connected?: boolean;
	activity?: string;
	queued: number;
	role?: { name: string; description: string };
	task?: { summary: string; state?: string };
};
export type Traffic = {
	id: string;
	from: string;
	to: string;
	at: string;
	reply_to?: string;
	expects_reply?: boolean;
	seen_at?: string;
};
export type Snapshot = {
	sessions: Session[];
	traffic: Traffic[];
	traffic_supported: boolean;
};
export const kind = (m: Traffic) =>
	m.reply_to ? "reply" : m.expects_reply ? "ask" : "send";
// Follow retained reply IDs, never names or timing. Siblings can share an evicted parent.
export function thread(rows: Traffic[], id: string): Set<string> {
	const adjacent = new Map<string, string[]>();
	function link(a: string, b: string) {
		const links = adjacent.get(a);
		if (links) links.push(b);
		else adjacent.set(a, [b]);
	}
	for (const row of rows)
		if (row.reply_to) {
			link(row.id, row.reply_to);
			link(row.reply_to, row.id);
		}
	const ids = new Set<string>();
	const stack = [id];
	while (stack.length) {
		const next = stack.pop()!;
		if (ids.has(next)) continue;
		ids.add(next);
		for (const peer of adjacent.get(next) ?? []) stack.push(peer);
	}
	return ids;
}
