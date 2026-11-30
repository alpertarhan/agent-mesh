type Role = { name: string; description?: string };
export type Session = {
	id: string;
	name?: string;
	harness?: string;
	parent?: string;
	/** Self-declared lead (agm report-to): a display label that routes no mail. */
	reports_to?: string;
	depth?: number;
	live: boolean;
	connected?: boolean;
	queued: number;
	activity?: string;
	presence?: {
		model?: string;
		provider?: string;
		context?: { tokens: number; window: number };
		/** What a waiting agent waits for: a short string such as "permission" or "prompt". Optional; the broker may not send it. */
		waiting_for?: string;
	};
	task?: { summary: string; state?: string; waiting_for?: string; /** the message this work answers, set with agm task set -request */ request_id?: string };
	role?: Role;
		/** How its harness takes in mail, when known: pushed to it, read at its next prompt, or read only when it runs agm inbox. Documented harness behaviour, not a receipt. */
		mail?: "push" | "prompt" | "inbox";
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
type Level = "mailbox" | "linked" | "observed";
export const levelOf = (s: Session): Level =>
	!(s.live || s.connected) ? "mailbox" : s.presence && !s.stale ? "observed" : "linked";
/**
 * The display's second line: a blocked task says why, in amber; a waiting agent says what it waits for, in amber;
 * otherwise the task's summary. Null when there is nothing to say.
 */
export function secondLine(s: Session): { text: string; amber: boolean; title: string } | null {
	const task = s.task && (s.task.summary || s.task.waiting_for) ? s.task : null;
	if (task?.state === "blocked") {
		const why = task.waiting_for || task.summary;
		return { text: `blocked · ${why}`, amber: true, title: `${task.summary}${task.waiting_for ? ` — waiting for ${task.waiting_for}` : ""} (agm task)` };
	}
	const reason = s.presence?.waiting_for?.trim();
	if (stateOf(s) === "waiting" && reason) return { text: reason, amber: true, title: `Waiting for ${reason} (agm inspect)` };
	return task ? { text: task.summary, amber: false, title: `${task.summary}${task.waiting_for ? ` — waiting for ${task.waiting_for}` : ""} (agm task)` } : null;
}
/** An agent that waits for the user: its reported state is waiting, or its task is blocked. Only a housing that reports can say so. */
export const needsYou = (s: Session) => levelOf(s) === "observed" && (stateOf(s) === "waiting" || s.task?.state === "blocked");
export const harnessOf = (s: Session) => s.harness || "unknown";

/** Broker ids are free-form claims; quote them before pasting into a shell. */
export const shq = (s: string) => "'" + s.replace(/'/g, "'\\''") + "'";

/** A browser-stored id set is hostile input: impossible state resets to empty. */
export function readStringSet(raw: string | null | undefined): Set<string> {
	if (!raw) return new Set();
	try {
		const value = JSON.parse(raw);
		return Array.isArray(value) ? new Set(value.filter((v): v is string => typeof v === "string")) : new Set();
	} catch {
		return new Set();
	}
}

/** Keep only retained message ids so long sessions do not grow the set forever. */
export function pruneFresh(known: Set<string>, rows: string[]): void {
	const retained = new Set(rows);
	for (const id of known) if (!retained.has(id)) known.delete(id);
}

/** An agent idle with a task on its plate for this long gets a clock: it may be finished without saying so. */
const QUIET_MS = 20 * 60_000;
export const isQuiet = (s: Session, now = Date.now()) =>
	levelOf(s) === "observed" && stateOf(s) === "idle" && !!s.task?.summary && now - Date.parse(s.state_since ?? "") >= QUIET_MS;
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

/** The work linked to a message: the task its taker reported with `agm task set -request`. The taker's own claim, not proof. */
export function workOf(sessions: Session[], id: string): { by: string; task: NonNullable<Session["task"]> } | null {
	for (const s of sessions) if (s.task?.request_id === id && s.task.state) return { by: s.id, task: s.task };
	return null;
}
/** What the tape says of an unanswered ask with work linked to it: the state its taker claims. Null for any other state. */
export const claim = (state: string): "Accepted" | "Working" | "Blocked" | "Done, no reply" | null =>
		state === "done" ? "Done, no reply" : state === "blocked" ? "Blocked" : state === "working" ? "Working" : state === "accepted" ? "Accepted" : null;
/** The mail of the last twenty seconds makes a figure glad, then buzzing, then on fire. */
export const HEAT_MS = 20_000;
export const HEAT = { glad: 2, buzzing: 5, fire: 9 } as const;
export type Heat = keyof typeof HEAT;
/** When each row of that window reached its receiver, oldest first, per receiver. */
export function recent(rows: Traffic[], now: number): Map<string, number[]> {
	const out = new Map<string, number[]>();
	for (const t of rows) {
		const at = Date.parse(t.at);
		if (!(at > now - HEAT_MS && at <= now + 1000)) continue;
		const times = out.get(t.to);
		if (times) times.push(at);
		else out.set(t.to, [at]);
	}
	for (const times of out.values()) times.sort((a, b) => a - b);
	return out;
}
export const heatOf = (n: number): Heat | null => (n >= HEAT.fire ? "fire" : n >= HEAT.buzzing ? "buzzing" : n >= HEAT.glad ? "glad" : null);

/** Asks no retained row answers (some row with reply_to equal to its id). */
export function unanswered(rows: Traffic[]): Traffic[] {
	const answered = new Set(rows.map((r) => r.reply_to));
	return rows.filter((r) => kind(r) === "ask" && !answered.has(r.id));
}

export type Selection =
	| { type: "agent"; id: string }
	| { type: "message"; id: string }
	| null;
