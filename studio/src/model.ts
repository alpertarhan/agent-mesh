export type Role = { name: string; description?: string };
export type Session = {
	id: string;
	name?: string;
	harness?: string;
	parent?: string;
	depth?: number;
	live: boolean;
	connected?: boolean;
	queued: number;
	activity?: string;
	presence?: { model?: string; provider?: string; context?: { tokens: number; window: number } };
	task?: { summary: string; state?: string; waiting_for?: string };
	role?: Role;
	/** From the broker's presence, when the host has one. Not drawn yet. */
	stale?: boolean;
	state_since?: string;
	updated_at?: string;
	active_tools?: string[];
};
export type Kind = "ask" | "reply" | "send";
export type Traffic = {
	id: string;
	from: string;
	to: string;
	at: string;
	reply_to?: string;
	expects_reply?: boolean;
	/** First 200 code points, one line. The full text comes only from /api/message. */
	preview?: string;
	seen_at?: string;
};
/** GET /api/message: the full text of one message, never an attachment path. */
export type Message = {
	id: string;
	from: string;
	to: string;
	text: string;
	at: string;
	reply_to?: string;
	expects_reply?: boolean;
	attachments?: number;
};
export type Snapshot = {
	sessions: Session[];
	traffic: Traffic[];
	traffic_supported: boolean;
};
export const kind = (m: { reply_to?: string | null; expects_reply?: boolean | null }): Kind =>
	m.reply_to ? "reply" : m.expects_reply ? "ask" : "send";
/** A session shows the state its harness reported while it is reachable, otherwise offline. */
export const stateOf = (s: Session) =>
	s.live || s.connected ? s.activity || "unknown" : "offline";
/** How far the daemon reaches the session: mailbox only, linked (live or connected, no fresh presence) or observed. */
export type Level = "mailbox" | "linked" | "observed";
export const levelOf = (s: Session): Level =>
	!(s.live || s.connected) ? "mailbox" : s.presence && !s.stale ? "observed" : "linked";
export const harnessOf = (s: Session) => s.harness || "unknown";
export const clock = (v: string | undefined) =>
	v
		? new Date(v).toLocaleTimeString(undefined, {
				hour12: false,
				hour: "2-digit",
				minute: "2-digit",
				second: "2-digit",
			})
		: "";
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
/** What the broker confirmed about a message: a reply, a seen mark, or nothing yet. */
export function delivery(
	rows: Traffic[],
	m: Traffic,
): "replied" | "awaiting reply" | "seen" | "unseen" {
	if (rows.some((r) => r.reply_to === m.id)) return "replied";
	if (kind(m) === "ask") return "awaiting reply";
	return m.seen_at ? "seen" : "unseen";
}

/** Asks no retained row answers (some row with reply_to equal to its id). */
export function unanswered(rows: Traffic[]): Traffic[] {
	const answered = new Set(rows.map((r) => r.reply_to));
	return rows.filter((r) => kind(r) === "ask" && !answered.has(r.id));
}

export type Selection =
	| { type: "agent"; id: string }
	| { type: "message"; id: string }
	| { type: "cable"; key: string }
	| null;
