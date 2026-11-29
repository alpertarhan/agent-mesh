import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { HANG_MS, LEAVE_MS, RIDE_MS, leads, rails, sections, tickets, type Ticket } from "../layout";
import { Arrow } from "../icons";
import { delivery, harnessOf, type Selection, type Session, type Traffic } from "../model";
import { Tag } from "./Tag";

const NONE: Traffic[] = [];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** At most this many tickets hang on the rails: the newest. */
const MOST = 12;
const SLIP_W = 336;
const SLIP_H = 50;
/** How far apart two tickets under neighbouring labels stand: enough to read who they are for. */
const FAN = 72;
/** The share of a ride spent on the rails; the rest is the drop onto the receiver's hook. */
const GLIDE = 0.78;

type Box = { x: number; w: number; top: number; h: number; rail: number };
type Plan = { w: number; end: [number, number]; path: number[] | null };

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
	// The clock restarts with every new row, then ticks only when a ticket is about to dock or leave.
	useEffect(() => {
		if (flowing) setNow(Date.now());
	}, [fresh, flowing]);
	const slips = useMemo(() => tickets(fresh, now, ride).slice(0, MOST), [fresh, now, ride]);
	// One timer for the next change on the rails: a ticket docking or leaving.
	useEffect(() => {
		if (!slips.length || !flowing) return;
		const next = Math.min(...slips.map((t) => (t.state === "riding" ? ride : t.state === "hanging" ? ride + HANG_MS : ride + HANG_MS + LEAVE_MS) - t.age));
		const id = window.setTimeout(() => setNow(Date.now()), Math.max(20, next + 10));
		return () => window.clearTimeout(id);
	}, [slips, ride, flowing]);

	useLayoutEffect(() => {
		const el = root.current;
		if (!el) return;
		// The content box: the padding around the rails holds no label.
		const measure = () => setWidth(el.clientWidth - parseFloat(getComputedStyle(el).paddingLeft) - parseFloat(getComputedStyle(el).paddingRight));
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

	const plans = useMemo(() => fan(slips, boxes, width), [slips, boxes, width]);

	// role: the label names the group for screen readers.
	return (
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
									onSelect={(id) => onSelect({ type: "agent", id })}
								/>
							))}
						</ul>
					))}
				</div>
			))}
			<div className="tickets">
				{[...slips].reverse().map((t) => {
					const plan = plans.get(t.id);
					if (!plan) return null;
					const row = rows.find((r) => r.id === t.id) ?? null;
					const said = row ? delivery(rows, row) : null;
					const word = said === "replied" ? "Replied" : said === "awaiting reply" ? "Awaiting reply" : said === "seen" ? "Seen" : "Sent";
					return (
						<Slip key={t.id} t={t} plan={plan} word={t.state === "riding" ? "" : word} pointed={pointed?.id === t.id} names={names} onPick={(id) => onSelect({ type: "message", id })} />
					);
				})}
			</div>
		</div>
	);
}

/**
 * Where each ticket sits. The oldest keeps the place under its receiver; a neighbour fans out to either side of it,
 * so each shows at least whom it is for. A riding ticket lands where it will hang.
 */
function fan(slips: Ticket[], boxes: Map<string, Box>, width: number): Map<string, Plan> {
	const w = Math.min(SLIP_W, width - 16);
	const limit = width - w - 8;
	const out = new Map<string, Plan>();
	const taken = new Map<number, number[]>();
	for (const t of [...slips].reverse()) {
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
		const a = boxes.get(t.from);
		const end: [number, number] = [x, b.top + b.h - 10];
		let path: number[] | null = null;
		if (a && t.state === "riding") {
			const x0 = Math.max(8, Math.min(limit, a.x + a.w / 2 - 40));
			const yA = a.rail - SLIP_H + 12;
			const yB = b.rail - SLIP_H + 12;
			path = a.rail === b.rail ? [x0, yA, x, yA] : [x0, yA, limit, yA, limit, yB, x, yB];
		}
		out.set(t.id, { w, end, path });
	}
	return out;
}

type SlipProps = { t: Ticket; plan: Plan; word: string; pointed: boolean; names: (id: string) => string; onPick: (id: string) => void };

/** One ticket: it rides the rails and drops onto the receiver's hook, where it stays until it leaves. */
function Slip({ t, plan, word, pointed, names, onPick }: SlipProps) {
	const node = useRef<HTMLButtonElement>(null);
	const { w, end, path } = plan;
	const key = JSON.stringify(plan) + t.state;
	useLayoutEffect(() => {
		const el = node.current;
		if (!el) return;
		const at = (x: number, y: number) => `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
		if (!path || t.state !== "riding") {
			el.style.transform = at(end[0], end[1]);
			return;
		}
		const pts = [...path, end[0], end[1]];
		const frames: Keyframe[] = [];
		for (let i = 0; i < pts.length; i += 2) frames.push({ transform: at(pts[i]!, pts[i + 1]!) });
		const last = frames.length - 1;
		frames.forEach((f, i) => {
			if (!i) return;
			f.offset = i === last ? 1 : Number((GLIDE * (i / (last - 1))).toFixed(3));
			f.easing = i === last ? "cubic-bezier(0.16, 1, 0.3, 1)" : "ease-in-out";
		});
		const anim = el.animate(frames, { duration: RIDE_MS + LEAVE_MS, fill: "forwards" });
		anim.currentTime = Math.min(t.age, RIDE_MS + LEAVE_MS);
		return () => anim.cancel();
	}, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- key carries the plan and the state
	const route = `${names(t.from)} to ${names(t.to)}`;
	const body = (
		<span className="slip" data-kind={t.kind}>
			<span className="who">
				{names(t.from)} <Arrow /> {names(t.to)} <em>{t.kind}</em>
			</span>
			<span className="prev">{t.preview || "No text"}</span>
			{word ? (
				<span className="word" key={word} data-kind={t.kind}>
					{word}
				</span>
			) : null}
		</span>
	);
	// Only a ticket that has landed is a control: a riding one is read as scenery.
	return (
		<button
			ref={node}
			type="button"
			className="ticket"
			data-state={t.state}
			data-point={pointed || undefined}
			style={{ width: w }}
			tabIndex={t.state === "riding" ? -1 : 0}
			aria-hidden={t.state === "riding" || undefined}
			aria-label={t.kind + ": " + route}
			onClick={() => onPick(t.id)}
		>
			{body}
		</button>
	);
}
