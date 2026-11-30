/** What the shelf needs to know about a session. */
export type LayoutSession = { id: string; name?: string; parent?: string; reports_to?: string };
export type LayoutTraffic = { id: string; from: string; to: string; at: string; reply_to?: string; expects_reply?: boolean; preview?: string };
export type Kind = "ask" | "reply" | "send";
export const kindOf = (m: Pick<LayoutTraffic, "reply_to" | "expects_reply">): Kind => (m.reply_to ? "reply" : m.expects_reply ? "ask" : "send");

export function toMs(at: unknown): number {
	const n = typeof at === "number" ? at : Number(at);
	if (Number.isFinite(n) && at !== "" && at !== null) return n;
	const d = Date.parse(String(at));
	return Number.isFinite(d) ? d : 0;
}

/** "48s", "4m", "1h 20m": how long something has been going on. */
export function waited(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	return m < 60 ? `${m}m` : `${Math.floor(m / 60)}h ${m % 60}m`;
}

/** The lead of a session: reportsTo when it names a session of the snapshot, else parent when it does, else none. */
export function leadOf(s: Pick<LayoutSession, "id" | "parent" | "reports_to">, ids: Set<string>): string | undefined {
	for (const id of [s.reports_to, s.parent]) if (id && id !== s.id && ids.has(id)) return id;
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

/** One crew on a shelf: a lead and the agents that report to it, agents with no lead at all, or the agents of one group. */
export type Section<T extends LayoutSession = LayoutSession> = {
	lead?: string;
	/** What a crew without a lead is named on its shelf: "Busy", "claude", "Pinned". */
	caption?: string;
	members: T[];
	/** A later piece of a crew too wide for one shelf; its lead stands only on the first. */
	tail?: boolean;
	/** How many members a folded crew hides behind its one figure. */
	fold?: number;
};

/** What the shelves are arranged by: who reports to whom (each lead a crew, or the whole tree), the state each agent is in, or its harness. */
export type View = "team" | "tree" | "state" | "harness";

const byName = (a: LayoutSession, b: LayoutSession) => (a.name ?? a.id).localeCompare(b.name ?? b.id) || (a.id < b.id ? -1 : 1);

/**
 * The order of the crews: every agent that has reports leads its own crew, by name, with the reports that lead
 * nobody after it; an agent that has reports of its own stands as a lead and says whom it is under. Agents with no
 * lead and no reports close the line together.
 */
export function sections<T extends LayoutSession>(sessions: T[], groupBy?: (s: T) => string): Section<T>[] {
	if (groupBy) {
		// Named crews, in the order the list first names each, every crew by name within.
		const groups = new Map<string, T[]>();
		for (const s of sessions) groups.set(groupBy(s), [...(groups.get(groupBy(s)) ?? []), s]);
		return [...groups].map(([caption, members]) => ({ caption, members: [...members].sort(byName) }));
	}
	const lead = leads(sessions);
	const reports = new Map<string, T[]>();
	for (const s of sessions) {
		const l = lead.get(s.id);
		if (l) reports.set(l, [...(reports.get(l) ?? []), s]);
	}
	const heads = sessions.filter((s) => reports.has(s.id)).sort(byName);
	const out: Section<T>[] = heads.map((h) => ({ lead: h.id, members: [h, ...(reports.get(h.id) ?? []).filter((m) => !reports.has(m.id)).sort(byName)] }));
	const rest: T[] = sessions.filter((s) => !reports.has(s.id) && !lead.has(s.id)).sort(byName);
	if (rest.length) out.push({ members: rest });
	return out;
}

/**
 * The crews of the Tree arrangement: `agm list -tree` as a picture. Every agent that has reports and no lead of its own
 * stands at the head of one crew with all that hang under it, depth first: each report followed by that report's own.
 * An agent with neither lead nor reports closes the line with the others.
 */
export function trees<T extends LayoutSession>(sessions: T[]): Section<T>[] {
	const lead = leads(sessions),
		kids = new Map<string, T[]>();
	for (const s of sessions) {
		const l = lead.get(s.id);
		if (l) kids.set(l, [...(kids.get(l) ?? []), s]);
	}
	const seen = new Set<string>();
	const walk = (root: T): T[] => {
		seen.add(root.id);
		return [root, ...(kids.get(root.id) ?? []).sort(byName).flatMap((c) => (seen.has(c.id) ? [] : walk(c)))];
	};
	const out: Section<T>[] = [],
		rest: T[] = [];
	for (const s of sessions) {
		if (lead.has(s.id) || seen.has(s.id)) continue;
		const members = walk(s);
		if (members.length > 1) out.push({ lead: s.id, members });
		else rest.push(s);
	}
	out.sort((a, b) => byName(a.members[0]!, b.members[0]!));
	if (rest.length) out.push({ members: rest.sort(byName) });
	return out;
}

/** The narrowest a figure with its nameplate, the room between figures and between crews, in px. */
export const TAG_MIN = 92;
export const TAG_GAP = 4;
export const GROUP_GAP = 28;
/** The place a crew keeps at its left end when it is named by a caption instead of a lead. */
export const CAPTION_W = 64;

/** The figures a crew stands: its members, and the count a folded crew shows beside its one figure. */
export const sizeOf = (p: Section) => p.members.length + (p.fold ? 1 : 0);

/** The width a shelf of n figures in g crews needs, c of them named by a caption instead of a lead. */
export const shelfWidth = (n: number, g: number, c = 0) => n * TAG_MIN + (n - 1) * TAG_GAP + (g - 1) * GROUP_GAP + c * CAPTION_W;

/** How many figures fit side by side on a shelf of this width, one crew or more. */
export const perShelf = (width: number) => Math.max(1, Math.floor((width + TAG_GAP) / (TAG_MIN + TAG_GAP)));

/** A crew too wide for an empty shelf is cut into pieces that fit; its lead stands only on the first. */
function cut<T extends LayoutSession>(sec: Section<T>, width: number): Section<T>[] {
	// A caption takes the place of most of a figure at the crew's left end.
	const fit = sec.caption ? Math.max(1, Math.floor((width - CAPTION_W + TAG_GAP) / (TAG_MIN + TAG_GAP))) : perShelf(width);
	if (sizeOf(sec) <= fit) return [sec];
	const out: Section<T>[] = [];
	for (let i = 0; i < sec.members.length; i += fit)
		out.push(i === 0 ? { ...sec, members: sec.members.slice(0, fit) } : { lead: sec.lead, caption: sec.caption, tail: true, members: sec.members.slice(i, i + fit) });
	return out;
}

/**
 * The crews on their shelves. Each shelf fills from the left and a crew never splits unless it is alone wider
 * than the shelf; a crew that does not fit the free end waits for a later shelf, and a later one that fits whole
 * takes that end, so a shelf of ten and a shelf of eight never leave four and six places empty.
 */
export function shelves<T extends LayoutSession>(sections: Section<T>[], width: number): Section<T>[][] {
	const fit = perShelf(width);
	const rest: Section<T>[] = [];
	for (const sec of sections) rest.push(...cut(sec, width));
	const out: Section<T>[][] = [];
	while (rest.length) {
		const shelf: Section<T>[] = [];
		let n = 0;
		for (let i = 0; i < rest.length && n < fit; ) {
			const p = rest[i]!;
			if (shelf.length && shelfWidth(n + sizeOf(p), shelf.length + 1, shelf.filter((x) => x.caption).length + (p.caption ? 1 : 0)) > width) {
				i++;
				continue;
			}
			shelf.push(p);
			n += sizeOf(p);
			rest.splice(i, 1);
			i = 0;
		}
		out.push(shelf);
	}
	return out;
}

/** A message in the air: it flies from the figure that sent it, lands as a note at the figure it is for, and leaves. */
export type NoteState = "winding" | "flying" | "catching" | "hanging" | "leaving";
/** A note in play. wind and air are how long it was wound up for and how long it flies; replyTo is the ask it answers. */
export type Note = {
	id: string;
	from: string;
	to: string;
	kind: Kind;
	preview?: string;
	state: NoteState;
	age: number;
	replyTo?: string;
	wind: number;
	air: number;
};

/** A note is carried to where it hangs, hangs for a while, then fades. */
/** How each kind of message is thrown, in ms: wound up for, then in the air for. */
export const AIR = {
	/** a plain note */
	send: [220, 1150],
	/** a slow wind-up with a hold, and a high lob that floats down */
	ask: [420, 1500],
	/** a flick, low and straight */
	reply: [120, 900],
} as const satisfies Record<Kind, readonly [number, number]>;

export const CATCH_MS = 260;
export const HANG_MS = 20000;
export const LEAVE_MS = 400;
const STATES: NoteState[] = ["winding", "flying", "catching", "hanging", "leaving"];

/** When each state of a note begins, in ms from its row's time. With no flight there is no wind-up and no catch either. */
const begins = ([wind, air]: readonly [number, number]) => {
	const carry = air ? CATCH_MS : 0,

		rest = wind + air + carry;
	return [0, wind, wind + air, rest, rest + HANG_MS, rest + HANG_MS + LEAVE_MS];
};
/** How a note of this kind is thrown; nothing at all without motion. */
export const airOf = (kind: Kind, move: boolean): readonly [number, number] => (move ? AIR[kind] : [0, 0]);
/** How long until a note of this age changes state; nothing once it has left. */
export const nextChange = (age: number, kind: Kind, move: boolean): number => begins(airOf(kind, move)).find((t) => t > age) ?? Infinity;

/** The notes for traffic that arrived live, oldest first whatever order the snapshot lists them in. Without motion a note starts where it lands. */
export function notes(live: LayoutTraffic[], now: number, move: boolean): Note[] {
	const out: Note[] = [];

	for (const m of live) {
		const kind = kindOf(m),
			at = begins(airOf(kind, move));
		const age = now - Date.parse(m.at);
		if (age < 0 || age >= at[5]!) continue;
		out.push({
			id: m.id,
			from: m.from,
			to: m.to,
			kind,
			preview: m.preview,
			replyTo: m.reply_to,
			state: STATES[at.slice(1).findIndex((t) => age < t)],
			age,
			wind: at[1]!,
			air: at[2]! - at[1]!,
		});
	}
	return out.sort((x, y) => y.age - x.age);
}

/** Where a figure stands, in board pixels: measured after the figures are placed. under is where its mail hangs from. */
export type Box = { x: number; w: number; head: number; foot: number; under: number; shelf: number };
export type Frame = { at: number; x: number; y: number; r: number };
/** Where one note sits, its plane's path and, once, how far it is carried from the figure's hand to where it hangs. */
export type Plan = { w: number; end: [number, number]; frames: Frame[] | null; carry: [number, number] | null; gone?: boolean; /** set when nothing caught it: it dropped into the inbox under the nameplate */ slot?: boolean };
/** A note is never wider than this. */
export const NOTE_W = 300;
/** Where a figure's hand is when it lets a plane go or takes one: beside its head, toward the other figure. */
export const hand = (b: Box, side: number): [number, number] => [b.x + b.w / 2 + side * 20.5, b.head + 20];

/* Notes to one figure lie in a pile: the newest on top, with this many older ones showing an edge below it, this far apart,
 * in the room before the next shelf. */
const PILE = 3,
	STEP = 6;

/**
 * Where every note sits: centred under its receiver and kept inside the board, so that each figure stands over
 * its own mail, as wide as its place. Notes are placed newest first, and one that would lie under a newer note
 * at a neighbour is put away: what hangs never overlaps a neighbour's, so the newest can be read whole. A reply flies back
 * along the way its ask went: asked holds the paths of the asks that flew. Mail to a figure that nothing wakes (dozing)
  * is not caught: it drops under the nameplate, where its note hangs.
 */
export function place(
	notes: Note[],
	boxes: Map<string, Box>,
	width: number,
	asked: Map<string, Frame[]> = new Map(),
	dozing: Set<string> = new Set(),
): Map<string, Plan> {
	const kept: [number, number, string][] = [],
		pile = new Map<string, number>(),
		out = new Map<string, Plan>();
	for (const t of notes.slice().reverse()) {
		const b = boxes.get(t.to),
			a = boxes.get(t.from);
		if (!b) continue;
		const w = Math.min(NOTE_W, width - 16, Math.max(260, b.w)),
			x = Math.max(8, Math.min(width - w - 8, b.x + (b.w - w) / 2)),
			n = pile.get(t.to) ?? 0,
			end: [number, number] = [x, b.under + 6 + Math.min(n, PILE - 1) * STEP];
		// The plane leaves the sender's hand and is taken in the receiver's, each on the side that faces the other.
		const side = a && hand(a, 0)[0] > hand(b, 0)[0] ? -1 : 1,
			till: [number, number] = dozing.has(t.to) ? [end[0] + w / 2, end[1] + 8] : hand(b, -side),
			carry: [number, number] | null = a && !dozing.has(t.to) ? [till[0] - (end[0] + w / 2), till[1] - end[1]] : null;
		if (kept.some(([kx, kw, to]) => to !== t.to && x < kx + kw - 2 && kx < x + w - 2)) {
			out.set(t.id, { w, end, frames: null, carry, gone: true, slot: dozing.has(t.to) || undefined });
			continue;
		}
		pile.set(t.to, n + 1);
		kept.push([x, w, t.to]);
		// In flight. A reply goes back the way its ask came, when the ask flew from where its sender stands now.
		const from: [number, number] | undefined = a ? hand(a, side) : undefined,
			again = from && t.replyTo ? asked.get(t.replyTo) : undefined;
		out.set(t.id, { w, end, frames: !from || t.state !== "flying" ? null : ((again && back(again, from)) ?? flight(from, till, t.kind)), carry, slot: dozing.has(t.to) || undefined });
	}
	return out;
}
/**
 * A plane's path by the kind of message: it leaves the sender's hand, arcs over the shelf and settles into the
 * receiver's. A send goes fast and slows as it comes down, rocking a little as paper does. An ask is lobbed high
 * and floats, rocking more; a reply is flicked low and straight. All drop their nose into the hand. Seventeen
 * points, each with the plane's heading.
 */
export function flight(p0: [number, number], p2: [number, number], kind: Kind): Frame[] {
	const lob = kind === "ask" ? 1.7 : kind === "reply" ? 0.45 : 1,
		sway = kind === "ask" ? 9 : kind === "reply" ? 1.5 : 5,
		ease =
			kind === "ask"
				? (t: number) => (1 - Math.cos(Math.PI * t)) / 2
				: (t: number) => 1 - Math.pow(1 - t, kind === "reply" ? 2.2 : 1.8);
	// It never rises above the board, and the higher the hands already are, the less it needs to.
	const rise = Math.max(8, Math.min((34 + Math.abs(p2[0] - p0[0]) * 0.09) * lob, 64 * lob, p0[1] - 8));
	const p1: [number, number] = [(p0[0] + p2[0]) / 2, Math.min(p0[1], p2[1]) - rise * 2];
	const at = (t: number): [number, number] => [
		(1 - t) ** 2 * p0[0] + 2 * (1 - t) * t * p1[0] + t ** 2 * p2[0],
		(1 - t) ** 2 * p0[1] + 2 * (1 - t) * t * p1[1] + t ** 2 * p2[1],
	];
	const frames: Frame[] = [];
	const n = 16;
	for (let i = 0; i <= n; i++) {
		const t = i / n,
			e = ease(t);
		const [x, y] = at(e),
			[x2, y2] = at(Math.min(1, e + 0.02));
		const rock = sway * Math.sin(t * Math.PI * (kind === "ask" ? 3 : 4.4)) * (1 - t),
			dive = (t > 0.85 ? ((t - 0.85) / 0.15) * 34 : 0) * (x2 >= x ? 1 : -1);
		frames.push({ at: t, x, y, r: (Math.atan2(y2 - y, x2 - x) * 180) / Math.PI + rock + dive });
	}
	return frames;
}

/**
 * The way back for a reply: the path of its ask, walked from where that ended to where it began, leaving quickly
 * however the ask arrived. Nothing when the ask did not end where the one who answers now holds out a hand.
 */
export function back(ask: Frame[], from: [number, number]): Frame[] | null {
	const last = ask[ask.length - 1]!;
	if (Math.hypot(last.x - from[0], last.y - from[1]) > 24) return null;
	const pts = ask.map((f) => [f.x, f.y] as const).reverse(),
		along = [0];
	for (let i = 1; i < pts.length; i++) along.push(along[i - 1]! + Math.hypot(pts[i]![0] - pts[i - 1]![0], pts[i]![1] - pts[i - 1]![1]));
	const total = along[along.length - 1]!;
	return pts.map(([x, y], i) => {
		const q = pts[Math.min(i + 1, pts.length - 1)]!,
			[px, py] = pts[Math.max(i - 1, 0)]!;
		return { at: 1 - Math.pow(1 - along[i]! / total, 1 / 2.2), x, y, r: (Math.atan2(q[1] - py, q[0] - px) * 180) / Math.PI };
	});
}
