import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { HANG_MS, LEAVE_MS, RIDE_MS, leads, rails, sections, tickets, type Ticket, type TicketState } from "../layout";
import { Arrow } from "../icons";
import { delivery, harnessOf, type Selection, type Session, type Traffic } from "../model";
import { Tag } from "./Tag";

const NONE: Traffic[] = [];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** At most this many tickets hang on the rods at once: the newest. */
const MOST = 12;
const SLIP_W = 320;
/** How far apart two tickets under neighbouring labels stand: enough to read whom the second is for. */
const FAN = 148;
/** The rod, 6px thick; a ticket's ring rides its centre line. */
const ROD = 6;
/** The share of the ride spent on the rods, after a tenth spent lifting onto them; the rest is the drop onto the clip. */
const LIFT_END = 0.1;
const GLIDE_END = 0.72;
/** The size of a ticket on the move: a slim strip that only says whom it is for. It opens up when it lands. */
const SLIM_H = 30;
const SLIM_W = 200;
const EASE = "cubic-bezier(0.16, 1, 0.3, 1)";

type Box = { x: number; w: number; top: number; h: number; rail: number };
type Frame = { at: number; x: number; y: number; r: number; o?: number; s?: number; h: number; bw: number; ease: string };
type Plan = { w: number; end: [number, number]; frames: Frame[] | null };

type Props = {
	sessions: Session[];
	/** the newest traffic, undelayed: tickets leave from here. Null before the first snapshot. */
	live: Traffic[] | null;
	/** every row on hand, for what the broker confirmed about a ticket */
	rows: Traffic[];
	/** false while frozen or reconnecting: the clock stops, so tickets hold where they are and nothing new rides */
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
	// The first snapshot is retained history, not traffic: its rows never ride.
	const history = useRef<Set<string> | null>(null);
	if (!history.current && live) history.current = new Set(live.map((t) => t.id));
	const ride = calm() ? 0 : RIDE_MS;

	const fresh = useMemo(() => {
		const h = history.current;
		return live ? live.filter((t) => !h?.has(t.id)) : NONE;
	}, [live]);
	const slips = useMemo(() => tickets(fresh, now, ride).slice(0, MOST), [fresh, now, ride]);
	// The clock restarts with every new row, then ticks only when a ticket is about to dock or leave.
	useEffect(() => {
		if (flowing) setNow(Date.now());
	}, [fresh, flowing]);
	useEffect(() => {
		if (!slips.length || !flowing) return;
		const next = Math.min(...slips.map((t) => (t.state === "riding" ? ride : t.state === "hanging" ? ride + HANG_MS : ride + HANG_MS + LEAVE_MS) - t.age));
		const id = window.setTimeout(() => setNow(Date.now()), Math.max(20, next + 10));
		return () => window.clearTimeout(id);
	}, [slips, ride, flowing]);
	// When a ticket lands, the label it lands on dips once.
	const [hits, setHits] = useState<Record<string, number>>({});
	const seen = useRef(new Map<string, TicketState>());
	useEffect(() => {
		let bump: Record<string, number> | null = null;
		for (const t of slips) {
			if (seen.current.get(t.id) === "riding" && t.state === "hanging") (bump ??= {})[t.to] = Date.now();
			seen.current.set(t.id, t.state);
		}
		if (bump) setHits((h) => ({ ...h, ...bump }));
	}, [slips]);

	useLayoutEffect(() => {
		const el = root.current;
		if (!el) return;
		// The content box: the padding around the rods holds no label.
		const cs = getComputedStyle(el);
		const measure = () => setWidth(el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
		measure();
		const ro = new ResizeObserver(measure);
		ro.observe(el);
		return () => ro.disconnect();
	}, []);

	const groups = useMemo(() => sections(sessions), [sessions]);
	const rowsOf = useMemo(() => rails(groups, width), [groups, width]);
	// Where each label sits, for the tickets: measured after the labels are placed.
	const shape = width + ":" + rowsOf.map((r) => r.map((g) => g.members.map((m) => m.id).join(",")).join("|")).join("/");
	useLayoutEffect(() => {
		const el = root.current;
		if (!el || width <= 0) return;
		const base = el.getBoundingClientRect();
		const out = new Map<string, Box>();
		el.querySelectorAll<HTMLElement>(".railrow").forEach((row) => {
			const r = row.getBoundingClientRect();
			row.querySelectorAll<HTMLElement>(".slot").forEach((slot) => {
				const b = slot.getBoundingClientRect();
				out.set(slot.dataset.id!, { x: b.left - base.left, w: b.width, top: b.top - base.top, h: b.height, rail: r.top - base.top });
			});
		});
		setBoxes(out);
	}, [shape]); // eslint-disable-line react-hooks/exhaustive-deps -- width is part of shape

	const lead = useMemo(() => leads(sessions), [sessions]);
	const selectedId = selection?.type === "agent" ? selection.id : null;
	const dim = (s: Session) =>
		(needOnly && need.size > 0 && !need.has(s.id)) || (!!harness && harnessOf(s) !== harness) || (!!pointed && pointed.from !== s.id && pointed.to !== s.id);
	const plans = useMemo(() => place(slips, boxes, width), [slips, boxes, width]);

	return (
		// role: the label names the group for screen readers.
		<div className="board" ref={root} role="group" aria-label="Agents on the rail">
			{rowsOf.map((row, r) => (
				<div className="railrow" key={r}>
					{row.map((g, i) => (
						<ul
							className="group"
							key={g.lead ?? "solo" + i}
							style={{ flex: g.members.length + " 1 0%" }}
							aria-label={g.lead ? names(g.lead) + " and its reports" : "Agents with no lead"}
						>
							{g.members.map((s) => (
								<Tag
									key={s.id}
									s={s}
									big={s.id === g.lead}
									under={s.id !== g.lead && g.lead ? names(g.lead) : lead.has(s.id) ? names(lead.get(s.id)!) : undefined}
									dim={dim(s)}
									selected={s.id === selectedId}
									pointed={pointed?.from === s.id || pointed?.to === s.id}
									hit={hits[s.id]}
									onSelect={(id) => onSelect({ type: "agent", id })}
								/>
							))}
						</ul>
					))}
				</div>
			))}
			<div className="tickets">
				{/* Oldest first, so the newest lies on top of the pile. */}
				{slips.map((t) => {
					const plan = plans.get(t.id);
					if (!plan) return null;
					const row = rows.find((r) => r.id === t.id) ?? null;
					const said = row ? delivery(rows, row) : null;
					const word = said === "replied" ? "Replied" : said === "awaiting reply" ? "Awaiting reply" : said === "seen" ? "Seen" : "Sent";
					return (
						<Slip key={t.id} t={t} plan={plan} word={t.state === "riding" ? "Sent" : word} pointed={pointed?.id === t.id} names={names} onPick={(id) => onSelect({ type: "message", id })} />
					);
				})}
			</div>
		</div>
	);
}

const ride = (row: number) => row + ROD / 2;

/**
 * Where every ticket sits, oldest first. The oldest keeps the place under its receiver; a neighbour fans out to
 * either side of it, so each shows at least whom it is for.
 */
function place(slips: Ticket[], boxes: Map<string, Box>, width: number): Map<string, Plan> {
	const w = Math.min(SLIP_W, width - 16);
	const limit = width - w - 8;
	const out = new Map<string, Plan>();
	const taken = new Map<number, number[]>();
	for (const t of slips) {
		const b = boxes.get(t.to);
		if (!b) continue;
		const near = taken.get(b.rail) ?? [];
		const want = Math.max(8, Math.min(limit, b.x + 8));
		let x = want;
		for (let i = 1; near.some((p) => Math.abs(p - x) < FAN); i++) {
			if (want + i * FAN <= limit) x = want + i * FAN;
			else if (want - i * FAN >= 8) x = want - i * FAN;
			else break;
		}
		near.push(x);
		taken.set(b.rail, near);
		out.set(t.id, route(t, boxes.get(t.from), b, x, w, limit));
	}
	return out;
}

/**
 * A riding ticket is born under the label that sent it, lifts onto the rod, rides it (and down the rod's right end
 * to the receiver's rod when it must) and drops onto the receiver's clip. It swings a few degrees as a hung thing
 * does: it lags when it speeds up and leans in when it stops.
 */
function route(t: Ticket, a: Box | undefined, b: Box, x: number, w: number, limit: number): Plan {
	const end: [number, number] = [x, b.top + b.h - 9];
	if (!a || t.state !== "riding") return { w, end, frames: null };
	const yA = ride(a.rail);
	const legs: [number, number][] = a.rail === b.rail ? [[x, yA]] : [[limit, yA], [limit, ride(b.rail)], [x, ride(b.rail)]];
	const pts: [number, number][] = [[Math.max(8, Math.min(limit, a.x + 8)), yA], ...legs];
	const dir = pts.slice(1).map(([px], i) => Math.sign(px - pts[i]![0]));
	const len = pts.slice(1).map(([px, py], i) => Math.hypot(px - pts[i]![0], py - pts[i]![1]) || 1);
	const total = len.reduce((s, n) => s + n, 0);
	const frames: Frame[] = [
		{ at: 0, x: pts[0]![0], y: a.top + a.h - 9, r: 0, o: 0, s: 0.8, h: SLIM_H, bw: SLIM_W, ease: "ease-out" },
		{ at: LIFT_END, x: pts[0]![0], y: yA, r: 5 * (dir[0] ?? 0), o: 1, s: 0.8, h: SLIM_H, bw: SLIM_W, ease: "ease-in-out" },
	];
	let walked = 0;
(pts.slice(1) as [number, number][]).forEach(([px, py], i) => {
		walked += len[i]!;
		const next = dir[i + 1];
		frames.push({ at: Number((LIFT_END + (GLIDE_END - LIFT_END) * (walked / total)).toFixed(4)), x: px, y: py, r: next ? 5 * next : -4 * (dir[i] ?? 0), s: 0.8, h: SLIM_H, bw: SLIM_W, ease: "ease-in-out" });
	});
	const lean = dir.at(-1) || 1;
	frames.at(-1)!.ease = EASE;
	frames.push({ at: 0.84, x, y: end[1] + 4, r: 3 * lean, s: 1, h: 72, bw: w, ease: EASE });
	frames.push({ at: 0.93, x, y: end[1] - 1, r: -1.2 * lean, s: 1, h: 66, bw: w, ease: "ease-in-out" });
	frames.push({ at: 1, x, y: end[1], r: 0, s: 1, h: 68, bw: w, ease: "ease-out" });
	return { w, end, frames };
}

type SlipProps = { t: Ticket; plan: Plan; word: string; pointed: boolean; names: (id: string) => string; onPick: (id: string) => void };

/** One ticket. The button sits where it lands, so that is where it is clicked and focused; the slip inside rides and swings from there, and the fade out never fights the ride. */
function Slip({ t, plan, word, pointed, names, onPick }: SlipProps) {
	const slip = useRef<HTMLSpanElement>(null);
	const { w, end, frames } = plan;
	const key = JSON.stringify(plan) + t.state;
	useLayoutEffect(() => {
		const el = slip.current;
		if (!el) return;
		if (!frames || t.state !== "riding") return;
		// The button sits where the ticket lands; the ride is measured from there.
		const [ex, ey] = end;
		const anim = el.animate(
			frames.map((f) => ({
				offset: f.at,
				transform: `translate(${(f.x - ex).toFixed(1)}px, ${(f.y - ey).toFixed(1)}px) rotate(${f.r}deg) scale(${f.s ?? 1})`,
				height: f.h + "px",
				width: f.bw + "px",
				opacity: f.o ?? 1,
				easing: f.ease,
			})),
			{ duration: RIDE_MS, fill: "forwards" },
		);
		anim.currentTime = Math.min(t.age, RIDE_MS);
		return () => anim.cancel();
	}, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- key carries the plan and the state
	const [head, ...rest] = word.split(" ");
	return (
		// Only a ticket that has landed is a control: a riding one is read as scenery.
		<button
			type="button"
			className="ticket"
			data-state={t.state}
			data-point={pointed || undefined}
			style={{ width: w, left: end[0], top: end[1] }}
			tabIndex={t.state === "riding" ? -1 : 0}
			aria-hidden={t.state === "riding" || undefined}
			aria-label={`${t.kind}: ${names(t.from)} to ${names(t.to)}`}
			onClick={() => onPick(t.id)}
		>
			<span className="slip" ref={slip} data-kind={t.kind} data-word={t.state === "riding" ? undefined : word}>
				<i className="ring" aria-hidden="true" />
				<span className="who">
					<span className="names">
						<i className="dot" data-kind={t.kind} />
						<span className="pair">
							{/* On the move the strip names only whom it is for: the ride itself shows where it left. */}
							{t.state === "riding" ? (
								<>
									<Arrow /> {names(t.to)}
								</>
							) : (
								<>
									{names(t.from)} <Arrow /> {names(t.to)}
								</>
							)}
						</span>
					</span>
				</span>
				<span className="word" key={word}>
					{head}
					{rest.length ? <br /> : null}
					{rest.join(" ")}
				</span>
				<span className="prev">{t.preview || "No text"}</span>
			</span>
		</button>
	);
}
