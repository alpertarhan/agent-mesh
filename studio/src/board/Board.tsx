import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { CAPTION_W, FLY_MS, GROUP_GAP, HANG_MS, LEAVE_MS, TAG_MIN, leads, notes as liveNotes, sections, shelves, sizeOf, type Note, type Section, type View } from "../layout";
import { delivery, harnessOf, needsYou, stateOf, type Selection, type Session, type Traffic } from "../model";
import { kitOf } from "./Buddy";
import { Figure } from "./Figure";
import { Peek } from "./Peek";

const NONE: Traffic[] = [];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** At most this many notes hang under the shelves at once: the newest, and never wider than this. */
const MOST = 12;
const NOTE_W = 300;
/** The height of a figure's stand and the foot of its nameplate, as style.css sets them: where a note hangs from. */
/** A figure never stretches wider than this, so a small crew alone on a shelf leaves the rest of it empty. */
const FIG_MAX = 180;
const STAND = 56;
const PLATE_BOTTOM = 102;
/** The shelf of states, the waiting crew first; any other state counts as idle and is named as it is reported. */
const RANK: Record<string, number> = { busy: 1, idle: 2, unknown: 3, offline: 4 };
/** Crews stay folded from one visit to the next. */
const FOLDED = "studio.folded";
const readSet = (key: string) => new Set(JSON.parse(localStorage.getItem(key) ?? "[]") as string[]);
/** Where a plane's nose is in its own box, so a path is the plane's centre line. */
const PLANE = [9, 6];

/** Where a figure stands, for the notes: measured after the figures are placed. */
type Box = { x: number; w: number; head: number; foot: number; under: number; shelf: number };
type Frame = { at: number; x: number; y: number; r: number };
type Plan = { w: number; end: [number, number]; frames: Frame[] | null };

type Props = {
	sessions: Session[];
	/** the newest traffic, undelayed: notes leave from here. Null before the first snapshot. */
	live: Traffic[] | null;
	/** every row on hand, for what the broker confirmed about a note */
	rows: Traffic[];
	/** false while frozen or reconnecting: the clock stops, so notes hold where they are and nothing new flies */
	flowing: boolean;
	selection: Selection;
	harness: string;
	need: Set<string>;
	needOnly: boolean;
	/** the tape row under the pointer or the keyboard */
	pointed: Traffic | null;
	/** what the shelves are arranged by */
	view: View;
	/** the agents pinned to the crew at the front of the first shelf */
	pinned: Set<string>;
	names: (id: string) => string;
	onSelect: (s: Selection) => void;
};

export function Board({ sessions, live, rows, flowing, selection, harness, need, needOnly, view, pinned, pointed, names, onSelect }: Props) {
	const root = useRef<HTMLDivElement>(null);
	const [width, setWidth] = useState(0);
	const [now, setNow] = useState(() => Date.now());
	const [boxes, setBoxes] = useState<Map<string, Box>>(() => new Map());
	// The first snapshot is retained history, not traffic: its rows never fly.
	const history = useRef<Set<string> | null>(null);
	if (!history.current && live) history.current = new Set(live.map((t) => t.id));
	const fly = calm() ? 0 : FLY_MS;
	const byId = useMemo(() => new Map(sessions.map((s) => [s.id, s])), [sessions]);
	
		// Pointing at a figure raises a card with what its agent is doing; it leaves with the pointer, and stands aside
		// for the tray. It goes by the figure's place on screen, so it follows a figure that is walking.
		const [peek, setPeek] = useState<string | null>(null);
		const peekSoon = useRef<number | undefined>(undefined);
		const onPeek = (id: string | null) => {
			window.clearTimeout(peekSoon.current);
			peekSoon.current = id === null ? undefined : window.setTimeout(() => setPeek(id), 160);
			if (id === null) setPeek(null);
		};
		useEffect(() => () => window.clearTimeout(peekSoon.current), []);
		const peeked = peek && !selection ? byId.get(peek) : undefined;
		const placePeek = (el: HTMLElement | null) => {
			if (!el || !peek) return;
			const slot = root.current?.querySelector<HTMLElement>(`.slot[data-id="${CSS.escape(peek)}"]`);
			if (!slot) return;
			const r = slot.getBoundingClientRect(),
				plate = (slot.querySelector(".plate") ?? slot).getBoundingClientRect(),
				w = el.offsetWidth,
				h = el.offsetHeight;
			const left = Math.max(8, Math.min(r.left + r.width / 2 - w / 2, window.innerWidth - w - 8));
			const below = plate.bottom + 8,
				above = r.top - h - 8;
			const top = below + h <= window.innerHeight - 8 || above < 72 ? Math.min(below, window.innerHeight - h - 8) : above;
			el.style.left = left + "px";
			el.style.top = top + "px";
		};

	const fresh = useMemo(() => {
		const h = history.current;
		return live ? live.filter((t) => !h?.has(t.id)) : NONE;
	}, [live]);
	const notes = useMemo(() => liveNotes(fresh, now, fly).slice(0, MOST), [fresh, now, fly]);
	// The clock restarts with every new row, then ticks only when a note is about to land or leave.
	useEffect(() => {
		if (flowing) setNow(Date.now());
	}, [fresh, flowing]);
	useEffect(() => {
		if (!notes.length || !flowing) return;
		const next = Math.min(...notes.map((t) => (t.state === "flying" ? fly : t.state === "hanging" ? fly + HANG_MS : fly + HANG_MS + LEAVE_MS) - t.age));
		const id = window.setTimeout(() => setNow(Date.now()), Math.max(20, next + 10));
		return () => window.clearTimeout(id);
	}, [notes, fly, flowing]);
	// When a note lands, the figure it lands at hops once.
	const [hits, setHits] = useState<Record<string, number>>({});
	const seen = useRef(new Map<string, Note["state"]>());
	useEffect(() => {
		let bump: Record<string, number> | null = null;
		for (const t of notes) {
			if (seen.current.get(t.id) === "flying" && t.state === "hanging") (bump ??= {})[t.to] = Date.now();
			seen.current.set(t.id, t.state);
		}
		if (bump) setHits((h) => ({ ...h, ...bump }));
	}, [notes]);

	useLayoutEffect(() => {
		const el = root.current;
		if (!el) return;
		// The content box: the padding around the shelves holds no figure.
		const cs = getComputedStyle(el);
		const measure = () => setWidth(el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
		measure();
		const ro = new ResizeObserver(measure);
		ro.observe(el);
		return () => ro.disconnect();
	}, []);

	// A folded crew stands behind one figure until it is opened again.
	const [folded, setFolded] = useState<Set<string>>(() => readSet(FOLDED));
	const keyOf = (g: Section) => g.lead ?? g.caption ?? "";
	const toggleFold = (g: Section) =>
		setFolded((old) => {
			const next = new Set(old);
			if (next.has(keyOf(g))) next.delete(keyOf(g));
			else next.add(keyOf(g));
			localStorage.setItem(FOLDED, JSON.stringify([...next]));
			return next;
		});
	// How the shelves are arranged. By state the waiting crew comes first; by harness the fullest crews come
	// first. Pinned agents stand in front, on a crew of their own, whatever the arrangement.
	const groups = useMemo(() => {
		const byName = (a: Session, b: Session) => (a.name ?? a.id).localeCompare(b.name ?? b.id);
		const count = new Map<string, number>();
		for (const s of sessions) count.set(harnessOf(s), (count.get(harnessOf(s)) ?? 0) + 1);
		const rank = (s: Session) => (needsYou(s) ? 0 : (RANK[stateOf(s)] ?? 2));
		const name = (s: Session) => (needsYou(s) ? "Waiting" : stateOf(s) === "unknown" ? "No signal" : stateOf(s)[0].toUpperCase() + stateOf(s).slice(1));
		const rest = sessions.filter((s) => !pinned.has(s.id));
		const order =
			view === "state"
				? [...rest].sort((a, b) => rank(a) - rank(b) || byName(a, b))
				: view === "harness"
					? [...rest].sort((a, b) => (count.get(harnessOf(b)) ?? 0) - (count.get(harnessOf(a)) ?? 0) || harnessOf(a).localeCompare(harnessOf(b)))
					: rest;
		const out = sections(order, view === "team" ? undefined : view === "state" ? name : harnessOf);
		const front = sessions.filter((s) => pinned.has(s.id)).sort(byName);
		if (front.length) out.unshift({ caption: "Pinned", members: front });
		// A folded crew keeps its lead, else its first agent, and says how many stand behind it.
		return out.map((g) => (g.members.length > 1 && folded.has(keyOf(g)) ? { ...g, members: [g.members.find((m) => m.id === g.lead) ?? g.members[0]], fold: g.members.length - 1 } : g));
	}, [sessions, view, pinned, folded]);
	const crews = useMemo(() => shelves(groups, width), [groups, width]);
	// Where each figure sits, for the notes: layout offsets, read after the figures are placed, so that a figure
	// walking to a new place is found where it will stand, not where it is on screen.
	const shape = width + ":" + crews.map((shelf) => shelf.map((g) => g.members.map((m) => m.id).join(",")).join("|")).join("/");
	useLayoutEffect(() => {
		const el = root.current;
		if (!el || width <= 0) return;
		const out = new Map<string, Box>();
		for (const slot of el.querySelectorAll<HTMLElement>(".slot")) {
			const crew = slot.closest<HTMLElement>(".crew")!,
				svg = slot.querySelector("svg");
			if (!svg) continue;
			const top = crew.offsetTop + slot.offsetTop;
			out.set(slot.dataset.id!, { x: crew.offsetLeft + slot.offsetLeft, w: slot.offsetWidth, head: top + STAND - svg.height.baseVal.value, foot: top + STAND, under: top + PLATE_BOTTOM, shelf: crew.offsetTop });
		}
		setBoxes(out);
	}, [shape]); // eslint-disable-line react-hooks/exhaustive-deps -- width is part of shape

	// A figure that changes place walks there from where it stood. Its place is kept after every render; at the first
	// layout of all the figures are where they are born, and nobody walks in.
	const places = useRef(new Map<string, [number, number]>());
	const walks = useRef(new Map<string, Animation>());
	const born = useRef(false);
	useLayoutEffect(() => {
		const el = root.current;
		if (!el || width <= 0) return;
		const now = new Map<string, [number, number]>();
		for (const slot of el.querySelectorAll<HTMLElement>(".slot")) {
			const crew = slot.closest<HTMLElement>(".crew")!,
				id = slot.dataset.id!,
				at: [number, number] = [crew.offsetLeft + slot.offsetLeft, crew.offsetTop + slot.offsetTop];
			now.set(id, at);
			walks.current.get(id)?.cancel();
			const was = born.current ? places.current.get(id) : undefined;
			if (!was || calm() || (was[0] === at[0] && was[1] === at[1])) continue;
			walks.current.set(id, slot.animate([{ transform: `translate(${was[0] - at[0]}px, ${was[1] - at[1]}px)` }, { transform: "none" }], { duration: 460, easing: "cubic-bezier(0.16, 1, 0.3, 1)" }));
		}
		// A figure that left takes its walk with it.
		for (const id of walks.current.keys()) if (!now.has(id)) walks.current.delete(id);
		places.current = now;
		born.current = true;
	}); // eslint-disable-line react-hooks/exhaustive-deps -- any render may move a figure

	const lead = useMemo(() => leads(sessions), [sessions]);
	// A lead carries its pennant on any shelf it stands on.
	const chiefs = useMemo(() => new Set(lead.values()), [lead]);
	const selectedId = selection?.type === "agent" ? selection.id : null;
	const dim = (s: Session) =>
		(needOnly && need.size > 0 && !need.has(s.id)) || (!!harness && harnessOf(s) !== harness) || (!!pointed && pointed.from !== s.id && pointed.to !== s.id);
	const plans = useMemo(() => place(notes, boxes, width), [notes, boxes, width]);

	// Tab lands on one figure; the arrow keys walk the shelf and step between shelves.
	const [stop, setStop] = useState<string | null>(null);
	const order = useMemo(() => crews.flatMap((shelf) => shelf.flatMap((g) => g.members.map((m) => m.id))), [crews]);
	const tabStop = stop ?? order[0];
	const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
		const el = (e.target as HTMLElement).closest<HTMLElement>(".figure");
		const scope = root.current;
		if (!el || !scope) return;
		const all = [...scope.querySelectorAll<HTMLElement>(".figure")];
		const tiers = [...scope.querySelectorAll<HTMLElement>(".shelf")];
		const row = el.closest<HTMLElement>(".shelf");
		let to: HTMLElement | undefined;
		if (e.key === "ArrowRight" || e.key === "ArrowLeft") to = all[all.indexOf(el) + (e.key === "ArrowRight" ? 1 : -1)];
		else if ((e.key === "ArrowDown" || e.key === "ArrowUp") && row) {
			const next = tiers[tiers.indexOf(row) + (e.key === "ArrowDown" ? 1 : -1)];
			if (next) {
				const line = [...next.querySelectorAll<HTMLElement>(".figure")];
				to = line[Math.min([...row.querySelectorAll(".figure")].indexOf(el), line.length - 1)];
			}
		} else if (e.key === "Home" || e.key === "End") to = all[e.key === "Home" ? 0 : all.length - 1];
		if (to) {
			e.preventDefault();
			to.focus();
		}
	};

	return (
		// role: each crew names its lead for screen readers.
		<div className="board" ref={root} role="group" aria-label="Agents on the shelves" onKeyDown={onKey}>
			{crews.map((shelf, r) => {
				// Every figure on a shelf is as wide as the others, whatever its crew keeps at its ends: a caption, or
				// the count a folded crew shows beside its one figure.
				const units = shelf.reduce((a, g) => a + g.members.length, 0),
					pads = shelf.reduce((a, g) => a + (g.caption ? CAPTION_W : 0) + (g.fold ? TAG_MIN : 0), 0),
					free = width - pads - GROUP_GAP * (shelf.length - 1);
				return (
					<div className="shelf" key={r}>
						{shelf.map((g, i) => {
							// The plank takes the colour of the lead a crew stands under; the waiting crew is amber; the rest are plain steel.
							const chief = g.lead ? byId.get(g.lead) : undefined;
							const team = chief ? kitOf(harnessOf(chief)).c : g.caption === "Waiting" ? "var(--amber)" : undefined;
							return (
								<ul
									key={(g.lead ?? g.caption ?? "solo") + i}
									className="crew"
									data-solo={!team || undefined}
									data-caption={g.caption || undefined}
									data-folded={g.fold ? "" : undefined}
									style={{ flex: "0 1 auto", width: (g.caption ? CAPTION_W : 0) + (g.fold ? TAG_MIN : 0) + Math.min((free * g.members.length) / units, g.members.length * FIG_MAX), ...(team ? { "--team": team } : {}) } as CSSProperties}
									aria-label={g.lead ? names(g.lead) + (g.tail ? ", more of its reports" : " and its reports") : (g.caption ?? "Agents with no lead")}
								>
									{g.caption ? (
										<li className="tab caption-tab">
											<span className="caption" aria-hidden="true">
												{g.caption}
											</span>
										</li>
									) : null}
									{g.members.map((s) => (
										<Figure
											key={s.id}
											s={s}
											lead={chiefs.has(s.id)}
											under={lead.has(s.id) ? names(lead.get(s.id)!) : undefined}
											dim={dim(s)}
											selected={s.id === selectedId}
											pointed={pointed?.from === s.id || pointed?.to === s.id}
											tabStop={s.id === tabStop}
											hit={hits[s.id]}
											onFocus={setStop}
											onPeek={onPeek}
											onSelect={(id) => onSelect({ type: "agent", id })}
										/>
									))}
									{g.members.length > 1 || g.fold ? (
										<li className="tab fold-tab">
											<button
												type="button"
												className="fold"
												aria-expanded={!!g.fold}
												aria-label={g.fold ? `Show the ${g.fold} agents folded behind this figure` : `Fold this crew of ${g.members.length}`}
												onClick={() => toggleFold(g)}
											>
												{g.fold ? "+" + g.fold : "–"}
											</button>
										</li>
									) : null}
								</ul>
							);
						})}
					</div>
				);
			})}
			{peeked && createPortal(<Peek s={peeked} rows={rows} names={names} place={placePeek} />, document.body)}
			<div className="notes">
				{/* Oldest first in the DOM. What would lie under a newer note has no place and is not rendered. */}
				{notes.map((t) => {
					const plan = plans.get(t.id);
					if (!plan || t.state === "flying") return null;
					const row = rows.find((r) => r.id === t.id) ?? null;
					const said = row ? delivery(rows, row) : null;
					const word = said === "replied" ? "Replied" : said === "awaiting reply" ? "Awaiting reply" : said === "seen" ? "Seen" : "Sent";
					return <Paper key={t.id} t={t} plan={plan} word={word} pointed={pointed?.id === t.id} names={names} onPick={(id) => onSelect({ type: "message", id })} />;
				})}
			</div>
			<div className="air" aria-hidden="true">
				{notes.map((t) => {
					const plan = plans.get(t.id);
					return plan?.frames && t.state === "flying" ? <Plane key={t.id} t={t} frames={plan.frames} /> : null;
				})}
			</div>
		</div>
	);
}

/**
 * Where every note sits: centred under its receiver and kept inside the board, so that each figure stands over
 * its own mail, as wide as its place. Notes are placed newest first, and one that would lie under a newer note
 * at a neighbour is not placed at all: what hangs never overlaps, so every note can be read whole.
 */
function place(notes: Note[], boxes: Map<string, Box>, width: number): Map<string, Plan> {
	const kept: [number, number][] = [];
	const out = new Map<string, Plan>();
	for (const t of notes.slice().reverse()) {
		const b = boxes.get(t.to);
		if (!b) continue;
		const w = Math.min(NOTE_W, width - 16, Math.max(260, b.w));
		const x = Math.max(8, Math.min(width - w - 8, b.x + (b.w - w) / 2));
		if (kept.some(([kx, kw]) => x < kx + kw - 2 && kx < x + w - 2)) continue;
		kept.push([x, w]);
		const end: [number, number] = [x, b.under + 6];
		out.set(t.id, { w, end, frames: t.state === "flying" ? flight(boxes.get(t.from), end) : null });
	}
	return out;
}
/**
 * A plane's path: it leaves the head of the figure that sent it, arcs over the shelf and comes down on the tape of the
 * note it will become. Fourteen points of one quadratic curve, each with the plane's heading.
 */
function flight(a: Box | undefined, end: [number, number]): Frame[] | null {
	if (!a) return null;
	const p0: [number, number] = [a.x + a.w / 2, a.head + 4];
	const p2: [number, number] = [end[0] + 18, end[1] - 2];
	const p1: [number, number] = [(p0[0] + p2[0]) / 2, Math.min(p0[1], p2[1]) - 36 - Math.min(70, Math.abs(p2[0] - p0[0]) * 0.12)];
	const at = (t: number): [number, number] => [
		(1 - t) ** 2 * p0[0] + 2 * (1 - t) * t * p1[0] + t ** 2 * p2[0],
		(1 - t) ** 2 * p0[1] + 2 * (1 - t) * t * p1[1] + t ** 2 * p2[1],
	];
	const frames: Frame[] = [];
	const n = 14;
	for (let i = 0; i <= n; i++) {
		const t = i / n;
		const [x, y] = at(t);
		const [x2, y2] = at(Math.min(1, t + 0.02));
		frames.push({ at: t, x, y, r: (Math.atan2(y2 - y, x2 - x) * 180) / Math.PI });
	}
	return frames;
}

type PaperProps = { t: Note; plan: Plan; word: string; pointed: boolean; names: (id: string) => string; onPick: (id: string) => void };

/**
 * A note that has landed. The button sits where the note hangs, so that is where it is clicked and focused; the paper
 * inside unfolds from its tape. The name on it is the sender's: the figure above is whom it is for.
 */
function Paper({ t, plan, word, pointed, names, onPick }: PaperProps) {
	const { w, end } = plan;
	return (
		<button
			type="button"
			className="note"
			data-state={t.state}
			data-point={pointed || undefined}
			style={{ width: w, left: end[0], top: end[1] }}
			aria-label={t.kind + ": " + names(t.from) + " to " + names(t.to) + ", " + word}
			onClick={() => onPick(t.id)}
		>
			<span className="paper" data-word={word} data-kind={t.kind}>
				<i className="tape" aria-hidden="true" />
				<span className="who">
					<i className="dot" data-kind={t.kind} />
					<span className="from">{names(t.from)}</span>
					<span className="word">{word}</span>
				</span>
				<span className="prev">{t.preview || "No text"}</span>
			</span>
		</button>
	);
}

/** The paper plane in flight. It picks up its path wherever the message is in its flight. */
function Plane({ t, frames }: { t: Note; frames: Frame[] }) {
	const el = useRef<HTMLSpanElement>(null);
	const key = JSON.stringify(frames);
	useLayoutEffect(() => {
		if (!el.current) return;
		const anim = el.current.animate(
			frames.map((f) => ({
				offset: f.at,
				transform:
					"translate(" +
					(f.x - PLANE[0]).toFixed(1) +
					"px, " +
					(f.y - PLANE[1]).toFixed(1) +
					"px) rotate(" +
					f.r.toFixed(1) +
					"deg) scale(1, " +
					(Math.abs(f.r) > 90 ? -1 : 1) +
					")",
			})),
			{ duration: FLY_MS, fill: "forwards" },
		);
		anim.currentTime = Math.min(t.age, FLY_MS);
		return () => anim.cancel();
	}, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- the key carries the whole path
	return (
		<span className="plane" ref={el}>
			<svg viewBox="0 0 18 12" width="18" height="12">
				<path d="M0 6.4 18 0 12.4 12 8.6 7.8z" fill="#fff" stroke="#17314b" strokeWidth="1" strokeLinejoin="round" />
				<path d="M8.6 7.8 18 0" stroke="#17314b" strokeWidth=".9" />
			</svg>
		</span>
	);
}
