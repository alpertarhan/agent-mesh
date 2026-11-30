import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { FLY_MS, HANG_MS, LEAVE_MS, leads, notes as liveNotes, sections, shelves, type Note } from "../layout";
import { delivery, harnessOf, type Selection, type Session, type Traffic } from "../model";
import { kitOf } from "./Buddy";
import { Figure } from "./Figure";

const NONE: Traffic[] = [];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** At most this many notes hang under the shelves at once: the newest, and never wider than this. */
const MOST = 12;
const NOTE_W = 300;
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
	names: (id: string) => string;
	onSelect: (s: Selection) => void;
};

export function Board({ sessions, live, rows, flowing, selection, harness, need, needOnly, pointed, names, onSelect }: Props) {
	const root = useRef<HTMLDivElement>(null);
	const [width, setWidth] = useState(0);
	const [now, setNow] = useState(() => Date.now());
	const [boxes, setBoxes] = useState<Map<string, Box>>(() => new Map());
	// The first snapshot is retained history, not traffic: its rows never fly.
	const history = useRef<Set<string> | null>(null);
	if (!history.current && live) history.current = new Set(live.map((t) => t.id));
	const fly = calm() ? 0 : FLY_MS;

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

	const groups = useMemo(() => sections(sessions), [sessions]);
	const crews = useMemo(() => shelves(groups, width), [groups, width]);
	const byId = useMemo(() => new Map(sessions.map((s) => [s.id, s])), [sessions]);
	// Where each figure sits, for the notes: measured after the figures are placed.
	const shape = width + ":" + crews.map((shelf) => shelf.map((g) => g.members.map((m) => m.id).join(",")).join("|")).join("/");
	useLayoutEffect(() => {
		const el = root.current;
		if (!el || width <= 0) return;
		const base = el.getBoundingClientRect();
		const out = new Map<string, Box>();
		el.querySelectorAll<HTMLElement>(".shelf").forEach((shelf) => {
			const top = shelf.getBoundingClientRect().top - base.top;
			shelf.querySelectorAll<HTMLElement>(".slot").forEach((slot) => {
				const svg = slot.querySelector("svg")?.getBoundingClientRect(),
					plate = slot.querySelector<HTMLElement>(".plate")?.getBoundingClientRect();
				if (!svg || !plate) return;
				const b = slot.getBoundingClientRect();
				out.set(slot.dataset.id!, { x: b.left - base.left, w: b.width, head: svg.top - base.top, foot: svg.bottom - base.top, under: plate.bottom - base.top, shelf: top });
			});
		});
		setBoxes(out);
	}, [shape]); // eslint-disable-line react-hooks/exhaustive-deps -- width is part of shape

	const lead = useMemo(() => leads(sessions), [sessions]);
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
			{crews.map((shelf, r) => (
				<div className="shelf" key={r}>
					{shelf.map((g, i) => {
						// The plank takes the colour of the lead this crew stands under; agents with no lead get plain steel.
						const chief = g.lead ?? g.cont;
						const chiefSession = chief ? byId.get(chief) : undefined;
						const team = chiefSession ? kitOf(harnessOf(chiefSession)).c : undefined;
						return (
							<ul
								key={(chief ?? "solo") + i}
								className="crew"
								data-solo={!chief || undefined}
								style={{ flex: g.members.length + " 1 0%", ...(team ? { "--team": team } : {}) } as CSSProperties}
								aria-label={g.lead ? names(g.lead) + " and its reports" : g.cont ? names(g.cont) + ", more of its reports" : "Agents with no lead"}
							>
								{g.members.map((s) => (
									<Figure
										key={s.id}
										s={s}
										lead={s.id === g.lead}
										under={s.id !== g.lead && lead.has(s.id) ? names(lead.get(s.id)!) : undefined}
										dim={dim(s)}
										selected={s.id === selectedId}
										pointed={pointed?.from === s.id || pointed?.to === s.id}
										tabStop={s.id === tabStop}
										hit={hits[s.id]}
										onFocus={setStop}
										onSelect={(id) => onSelect({ type: "agent", id })}
									/>
								))}
							</ul>
						);
					})}
				</div>
			))}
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
