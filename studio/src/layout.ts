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

/** One crew on a shelf: a lead and the agents that report to it, or agents with no lead at all. */
export type Section<T extends LayoutSession = LayoutSession> = {
	lead?: string;
	members: T[];
	/** A team too wide for one shelf goes on under this name; its lead stands only on the first. */
	cont?: string;
};

const byName = (a: LayoutSession, b: LayoutSession) => (a.name ?? a.id).localeCompare(b.name ?? b.id) || (a.id < b.id ? -1 : 1);

/**
 * The order of the crews: every agent that has reports leads its own crew, by name, with the reports that lead
 * nobody after it; an agent that has reports of its own stands as a lead and says whom it is under. Agents with no
 * lead and no reports close the line together.
 */
export function sections<T extends LayoutSession>(sessions: T[]): Section<T>[] {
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

/** The narrowest a figure with its nameplate, the room between figures and between crews, in px. */
export const TAG_MIN = 92;
export const TAG_GAP = 4;
export const GROUP_GAP = 28;

/** The width a shelf of n figures in g crews needs. */
export const shelfWidth = (n: number, g: number) => n * TAG_MIN + (n - 1) * TAG_GAP + (g - 1) * GROUP_GAP;

/** How many figures fit side by side on a shelf of this width, one crew or more. */
export const perShelf = (width: number) => Math.max(1, Math.floor((width + TAG_GAP) / (TAG_MIN + TAG_GAP)));

/** A crew too wide for an empty shelf is cut into pieces that fit; its lead stands on the first. */
function cut<T extends LayoutSession>(sec: Section<T>, fit: number): Section<T>[] {
	if (sec.members.length <= fit) return [sec];
	const out: Section<T>[] = [];
	for (let i = 0; i < sec.members.length; i += fit) out.push(i === 0 ? { ...sec, members: sec.members.slice(0, fit) } : { cont: sec.lead, members: sec.members.slice(i, i + fit) });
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
	for (const sec of sections) rest.push(...cut(sec, fit));
	const out: Section<T>[][] = [];
	while (rest.length) {
		const shelf: Section<T>[] = [];
		let n = 0;
		for (let i = 0; i < rest.length && n < fit; ) {
			const p = rest[i]!;
			if (shelf.length && shelfWidth(n + p.members.length, shelf.length + 1) > width) {
				i++;
				continue;
			}
			shelf.push(p);
			n += p.members.length;
			rest.splice(i, 1);
			i = 0;
		}
		out.push(shelf);
	}
	return out;
}

/** A message in the air: it flies from the figure that sent it, lands as a note at the figure it is for, and leaves. */
export type NoteState = "flying" | "hanging" | "leaving";
export type Note = { id: string; from: string; to: string; kind: Kind; preview?: string; state: NoteState; age: number };

/** A note flies for as long as its row takes to reach the tape, hangs for a while, then fades. */
export const FLY_MS = 1400;
export const HANG_MS = 20000;
export const LEAVE_MS = 400;

/** The notes for traffic that arrived live, oldest first whatever order the snapshot lists them in. fly is 0 under reduced motion: the note starts where it lands. */
export function notes(live: LayoutTraffic[], now: number, fly: number): Note[] {
	const out: Note[] = [];
	for (const m of live) {
		const age = now - Date.parse(m.at);
		if (age < 0 || age >= fly + HANG_MS + LEAVE_MS) continue;
		out.push({
			id: m.id,
			from: m.from,
			to: m.to,
			kind: kindOf(m),
			preview: m.preview,
			state: age < fly ? "flying" : age < fly + HANG_MS ? "hanging" : "leaving",
			age,
		});
	}
	return out.sort((x, y) => y.age - x.age);
}
