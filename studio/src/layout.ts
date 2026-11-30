/** What the rails need to know about a session. */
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

/** One group of labels on a rail: a lead and the agents that report to it, or agents with no lead at all. */
export type Section<T extends LayoutSession = LayoutSession> = { lead?: string; members: T[] };

const byName = (a: LayoutSession, b: LayoutSession) => (a.name ?? a.id).localeCompare(b.name ?? b.id) || (a.id < b.id ? -1 : 1);

/**
 * The order of the rails: every agent that has reports leads its own group, by name, with the reports that lead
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

/** The narrowest a label, the room between labels and the room between groups, in px. */
export const TAG_MIN = 136;
export const TAG_GAP = 5;
export const GROUP_GAP = 24;

/** The width a rail of n labels in g groups needs. */
export const railWidth = (n: number, g: number) => n * TAG_MIN + (n - 1) * TAG_GAP + (g - 1) * GROUP_GAP;

/** How many labels fit side by side on a rail of this width, one group or more. */
export const perRail = (width: number) => Math.max(1, Math.floor((width + TAG_GAP) / (TAG_MIN + TAG_GAP)));

/** A group too wide for an empty rail is cut into pieces that fit; its lead stays on the first. */
function cut<T extends LayoutSession>(sec: Section<T>, fit: number): Section<T>[] {
	if (sec.members.length <= fit) return [sec];
	const out: Section<T>[] = [];
	for (let i = 0; i < sec.members.length; i += fit)
		out.push({ lead: i === 0 ? sec.lead : undefined, members: sec.members.slice(i, i + fit) });
	return out;
}

/** The groups on their rails: each rail fills from the left and a group never splits unless it is alone wider than the rail. */
export function rails<T extends LayoutSession>(sections: Section<T>[], width: number): Section<T>[][] {
	const fit = perRail(width);
	const out: Section<T>[][] = [];
	let rail: Section<T>[] = [];
	for (const sec of sections)
		for (const part of cut(sec, fit)) {
			if (rail.length && railWidth(rail.reduce((n, s) => n + s.members.length, 0) + part.members.length, rail.length + 1) > width) {
				out.push(rail);
				rail = [];
			}
			rail.push(part);
		}
	if (rail.length) out.push(rail);
	return out;
}

/** A message on the rails: it rides from the label that sent it to the label that receives it, hangs there, and leaves. */
export type TicketState = "riding" | "hanging" | "leaving";
export type Ticket = { id: string; from: string; to: string; kind: Kind; preview?: string; state: TicketState; age: number };

/** A ticket rides as long as its row takes to reach the tape, hangs for a while, then fades. */
export const RIDE_MS = 1400;
export const HANG_MS = 20000;
export const LEAVE_MS = 400;

/** The tickets for traffic that arrived live, oldest first whatever order the snapshot lists them in. ride is 0 under reduced motion: the ticket starts where it lands. */
export function tickets(live: LayoutTraffic[], now: number, ride: number): Ticket[] {
	const out: Ticket[] = [];
	for (const m of live) {
		const age = now - Date.parse(m.at);
		if (age < 0 || age >= ride + HANG_MS + LEAVE_MS) continue;
		out.push({
			id: m.id,
			from: m.from,
			to: m.to,
			kind: kindOf(m),
			preview: m.preview,
			state: age < ride ? "riding" : age < ride + HANG_MS ? "hanging" : "leaving",
			age,
		});
	}
	return out.sort((x, y) => y.age - x.age);
}
