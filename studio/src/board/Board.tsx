import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { CAPTION_W, CATCH_MS, GROUP_GAP, TAG_MIN, leads, nextChange, notes as liveNotes, place, sections, shelves, trees, type Box, type Frame, type Note, type Plan, type Section, type View } from "../layout";
import { HEAT, HEAT_MS, claim, delivery, harnessOf, heatOf, needsYou, readStringSet, recent, stateOf, workOf, type Heat, type Selection, type Session, type Traffic } from "../model";
import { kitOf } from "./Buddy";
import { Figure, type Act } from "./Figure";
import { Peek } from "./Peek";

const NONE: Traffic[] = [];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
/** At most this many notes are on the board at once: the newest. When more are in play, the oldest give way. */
const MOST = 12;
/** A figure never stretches wider than this, so a small crew alone on a shelf leaves the rest of it empty. */
const FIG_MAX = 180;
/** The height of a figure's stand and the foot of its nameplate, as style.css sets them: where a note hangs from. */
const STAND = 56;
const PLATE_BOTTOM = 102;
/** The middle of the plank's front face, where the line from a lead to its report runs. */
const PLANK_MID = 59;
/** The shelf of states, the waiting crew first; any other state counts as idle and is named as it is reported. */
const RANK: Record<string, number> = { busy: 1, idle: 2, unknown: 3, offline: 4 };
/** Crews stay folded from one visit to the next. */
const FOLDED = "studio.folded";
const readSet = (key: string) => readStringSet(localStorage.getItem(key));
/** Where a plane's nose is in its own box, so a path is the plane's centre line. */
const PLANE = [9, 6];
/** One sender throws one plane at a time: the planes of a burst leave its hand this far apart. */
const TOSS_MS = 170;
/** After letting go, a figure's arm is still coming back while its plane is this far into its flight. */
const FOLLOW_MS = 520;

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
	const move = !calm();
	const byId = useMemo(() => new Map(sessions.map((s) => [s.id, s])), [sessions]);
		// Figures of a harness that nothing wakes: nothing reaches for their mail. It drops into the inbox to wait for a prompt.
		const dozing = useMemo(() => new Set(sessions.filter((s) => s.mail && s.mail !== "push").map((s) => s.id)), [sessions]);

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
	// One sender throws one plane at a time: the planes of a burst leave its hand a moment apart.
	const tossed = useMemo(() => {
		const out: Traffic[] = [],
			free = new Map<string, number>();
		for (const t of [...fresh].sort((a, b) => Date.parse(a.at) - Date.parse(b.at))) {
			const at = Date.parse(t.at),
				hand = free.get(t.from),
				start = hand === undefined ? at : Math.max(at, hand + TOSS_MS);
			free.set(t.from, start);
			out.push(start === at ? t : { ...t, at: new Date(start).toISOString() });
		}
		return out;
	}, [fresh]);

	const notes = useMemo(() => liveNotes(tossed, now, move).slice(-MOST), [tossed, now, move]);
	// Mail of the last twenty seconds, per figure: what makes it glad, then buzzing, then on fire. At most four are on
	// fire at once, and a figure that waits for the user keeps its worried face.
	const mail = useMemo(() => recent(rows, now), [rows, now]);
	const worried = useMemo(() => new Set(sessions.filter(needsYou).map((s) => s.id)), [sessions]);
	const onFire = useMemo(
		() => [...mail].filter(([, times]) => times.length >= HEAT.fire).sort((a, b) => b[1].length - a[1].length).slice(0, 4).map(([id]) => id),
		[mail],
	);
	const heat = useMemo(() => {
		const out = new Map<string, Heat>();
		for (const [id, times] of mail) {
			const h = times.length >= HEAT.fire && !onFire.includes(id) ? "buzzing" : heatOf(times.length);
			if (h && !worried.has(id)) out.set(id, h);
		}
		return out;
	}, [mail, onFire, worried]);
	// The clock restarts with every new row, then ticks only when something on the board is about to change: a note
	// changes state, a plane held back behind another is thrown, or a hot figure cools a step.
	useEffect(() => {
		if (flowing) setNow(Date.now());
	}, [fresh, flowing]);
	useEffect(() => {
		if (!flowing) return;
		const cools = [...mail].flatMap(([, times]) => {
			const h = heatOf(times.length);
			return h ? [times[times.length - HEAT[h]]! + HEAT_MS - now] : [];
		});
		const soon = Math.min(
			...notes.map((t) => nextChange(t.age, t.kind, move) - t.age),
			...tossed.filter((t) => Date.parse(t.at) > now).map((t) => Date.parse(t.at) - now),
			...cools,
		);
		if (!Number.isFinite(soon)) return;
		const id = window.setTimeout(() => setNow(Date.now()), Math.max(20, soon + 10));
		return () => window.clearTimeout(id);
	}, [notes, tossed, mail, move, flowing]);
	// When a plane is caught, the figure that caught it hops, and shows what it makes of the note.
	const [hits, setHits] = useState<Record<string, { at: number; kind: Note["kind"] }>>({});
	const seen = useRef(new Map<string, Note["state"]>());
	useEffect(() => {
		let bump: Record<string, { at: number; kind: Note["kind"] }> | null = null;
		for (const t of notes) {
			if (seen.current.get(t.id) === "flying" && t.state === "catching" && !dozing.has(t.to)) (bump ??= {})[t.to] = { at: Date.now(), kind: t.kind };
			seen.current.set(t.id, t.state);
		}
		const keep = new Set(notes.map((t) => t.id));
		for (const id of seen.current.keys()) if (!keep.has(id)) seen.current.delete(id);
		if (bump) setHits((h) => ({ ...h, ...bump }));
	}, [notes, dozing]);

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
		const out = view === "tree" ? trees(order) : sections(order, view === "team" ? undefined : view === "state" ? name : harnessOf);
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
	}, [shape]);

	// A figure that changes place walks there from where it stood. Its place is kept after every render; at the first
	// layout of all the figures are where they are born, and nobody walks in.
	const places = useRef(new Map<string, [number, number]>());
	const walks = useRef(new Map<string, Animation>());
	// A figure let down from its spawner's hand plays that out whatever else moves: a walk is cancelled and restarted, this is not.
	const lowers = useRef(new Map<string, Animation>());
	const lowered = useRef(new Set<string>());
	const born = useRef(false);
	useLayoutEffect(() => {
		const el = root.current;
		if (!el || width <= 0) return;
		const gestures = new Map<string, Act>();
		const now = new Map<string, [number, number]>();
		for (const slot of el.querySelectorAll<HTMLElement>(".slot")) {
			const crew = slot.closest<HTMLElement>(".crew")!,
				id = slot.dataset.id!,
				at: [number, number] = [crew.offsetLeft + slot.offsetLeft, crew.offsetTop + slot.offsetTop];
			now.set(id, at);
			walks.current.get(id)?.cancel();
			const was = born.current ? places.current.get(id) : undefined;
			// One just spawned is let down from its spawner's hand, small, onto its own place.
			const parent = born.current && handed.has(id) && !lowered.current.has(id) ? byId.get(id)!.parent : undefined;
			const from = parent ? (now.get(parent) ?? places.current.get(parent)) : undefined;
			if (from && !calm()) {
				lowered.current.add(id);
				const dx = from[0] - at[0] + (from[0] < at[0] ? 20 : -20);
				lowers.current.set(
					id,
					slot.animate(
						[
							{ transform: `translate(${dx}px, ${from[1] - at[1] - 14}px) scale(0.3)`, opacity: 0 },
							{ transform: `translate(${dx / 4}px, -18px) scale(0.8)`, opacity: 1, offset: 0.55 },
							{ transform: "translateY(0) scale(1.08, 0.9)", offset: 0.8 },
							{ transform: "none" },
						],
						{ duration: 900, easing: "cubic-bezier(0.16, 1, 0.3, 1)" },
					),
				);
				gestures.set(parent!, { kind: "place", key: id, side: from[0] <= at[0] ? 1 : -1 });
				continue;
			}
			if (!was || calm() || (was[0] === at[0] && was[1] === at[1])) continue;
			walks.current.set(id, slot.animate([{ transform: `translate(${was[0] - at[0]}px, ${was[1] - at[1]}px)` }, { transform: "none" }], { duration: 460, easing: "cubic-bezier(0.16, 1, 0.3, 1)" }));
		}
		// A figure that left takes its walk with it.
		for (const id of walks.current.keys()) if (!now.has(id)) walks.current.delete(id);
		for (const id of lowers.current.keys()) if (!now.has(id)) lowers.current.delete(id);
		if (gestures.size) {
			setPlacing(gestures);
			window.setTimeout(() => setPlacing((old) => new Map([...old].filter(([p]) => !gestures.has(p)))), 1100);
		}
		places.current = now;
		born.current = true;
	}); // eslint-disable-line react-hooks/exhaustive-deps -- any render may move a figure

	// Which asks have their answer on record.
	const answered = useMemo(() => new Set(rows.flatMap((r) => (r.reply_to ? [r.reply_to] : []))), [rows]);
	// The paths asks took, for their replies to come back along.
	const asked = useRef(new Map<string, Frame[]>());
	// What each figure is doing with its hands for the notes in the air.
	const middle = (id: string) => (boxes.get(id)?.x ?? 0) + (boxes.get(id)?.w ?? 0) / 2;
	const acts = useMemo(() => {
		const out = new Map<string, Act>();
		const toward = (from: string, to: string): 1 | -1 => (middle(to) >= middle(from) ? 1 : -1);
		for (const t of notes) {
			if (t.state === "winding" || (t.state === "flying" && t.age - t.wind < FOLLOW_MS)) {
				if (!out.has(t.from)) out.set(t.from, { kind: "throw", key: t.id, side: toward(t.from, t.to), note: t.kind });
			}
			// Nothing reaches out of a figure that nothing wakes: its mail drops into the inbox instead.
						if (dozing.has(t.to)) continue;
						if (t.state === "flying" && t.age - t.wind > t.air * 0.55) out.set(t.to, { kind: "reach", key: t.id, side: toward(t.to, t.from), note: t.kind });
			else if (t.state === "catching") out.set(t.to, { kind: "catch", key: t.id, side: toward(t.to, t.from), note: t.kind });
		}
		return out;
	}, [notes, boxes, dozing]); // eslint-disable-line react-hooks/exhaustive-deps -- middle reads boxes
	// A shelf glances at the figure that mail keeps coming to; whoever asked watches the one who owes the answer.
	const looks = useMemo(() => {
		const out = new Map<string, "l" | "r">();
		for (const t of notes) if (t.kind === "ask" && !answered.has(t.id) && boxes.has(t.to)) out.set(t.from, middle(t.to) < middle(t.from) ? "l" : "r");
		for (const shelf of crews) {
			const ids = shelf.flatMap((g) => g.members.map((m) => m.id));
			const star = ids.filter((id) => (mail.get(id)?.length ?? 0) >= HEAT.buzzing).sort((a, b) => (mail.get(b)?.length ?? 0) - (mail.get(a)?.length ?? 0))[0];
			if (!star) continue;
			for (const id of ids) if (id !== star && !acts.has(id) && !out.has(id)) out.set(id, middle(id) < middle(star) ? "r" : "l");
		}
		return out;
	}, [crews, mail, notes, answered, boxes, acts]); // eslint-disable-line react-hooks/exhaustive-deps -- middle reads boxes
	// A figure new to the shelf drops onto it. The first snapshot is nobody's arrival.
	const known = useRef<Set<string> | null>(null);
	const arrived = useMemo(() => {
		const ids = new Set(sessions.map((s) => s.id));
		const out = new Set<string>();
		if (known.current) for (const id of ids) if (!known.current.has(id)) out.add(id);
		known.current = ids;
		return out;
	}, [sessions]);
	// A figure whose spawner stands on the board is set down by it, from its hand, instead of dropping in.
	const handed = useMemo(() => new Set([...arrived].filter((id) => boxes.has(byId.get(id)?.parent ?? ""))), [arrived, byId, boxes]);
	// The spawner's gesture: set once the figures are placed, cleared when it has run its course.
	const [placing, setPlacing] = useState<Map<string, Act>>(() => new Map());
	const lead = useMemo(() => leads(sessions), [sessions]);
	// A lead carries its pennant on any shelf it stands on.
	const chiefs = useMemo(() => new Set(lead.values()), [lead]);
	const selectedId = selection?.type === "agent" ? selection.id : null;
	const onSelectFigure = useCallback((id: string) => onSelect({ type: "agent", id }), [onSelect]);
	const dim = (s: Session) =>
		(needOnly && need.size > 0 && !need.has(s.id)) || (!!harness && harnessOf(s) !== harness) || (!!pointed && pointed.from !== s.id && pointed.to !== s.id);
	const plans = useMemo(() => place(notes, boxes, width, asked.current, dozing), [notes, boxes, width, dozing]);
	// A reply leaves its path drawn in the air for a moment: the thread shows as a line going back.
	const [rallies, setRallies] = useState<{ id: string; d: string; at: number }[]>([]);
	const drawn = useRef(new Set<string>());
	useEffect(() => {
		const add: { id: string; d: string; at: number }[] = [];
		for (const t of notes) {
			const frames = plans.get(t.id)?.frames;
			if (t.state !== "flying" || !frames) continue;
			// The way an ask went is kept for its reply to come back along.
			if (t.kind === "ask") asked.current.set(t.id, frames);
			if (t.kind !== "reply" || drawn.current.has(t.id)) continue;
			drawn.current.add(t.id);
			add.push({ id: t.id, d: frames.map((f, i) => (i ? "L" : "M") + f.x.toFixed(0) + " " + f.y.toFixed(0)).join(""), at: now });
		}
		// The newest sixty ways are enough to remember.
		while (asked.current.size > 60) asked.current.delete(asked.current.keys().next().value!);
		const keep = new Set(notes.map((t) => t.id));
		for (const id of drawn.current) if (!keep.has(id)) drawn.current.delete(id);
		if (add.length || rallies.some((r) => now - r.at > 3000)) setRallies((old) => [...old, ...add].filter((r) => now - r.at < 3000).slice(-6));
	}, [notes, plans, now, rallies]);

	// Who leads whom, and who spawned whom: a line along the plank from one to the other when both stand on the same
	// shelf. By state or harness an agent stands far from its lead, and the lines would only cross.
	const ties = useMemo(() => {
		const out: { from: string; to: string; spawn: boolean }[] = [];
		for (const s of sessions) {
			if (s.parent && s.parent !== s.id && s.parent !== s.reports_to && byId.has(s.parent)) out.push({ from: s.parent, to: s.id, spawn: true });
			if (s.reports_to && s.reports_to !== s.id && byId.has(s.reports_to)) out.push({ from: s.reports_to, to: s.id, spawn: false });
		}
		return out;
	}, [sessions, byId]);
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
									aria-label={g.lead ? names(g.lead) + (view === "tree" ? "'s tree" : g.tail ? ", more of its reports" : " and its reports") : (g.caption ?? "Agents with no lead")}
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
											act={acts.get(s.id) ?? placing.get(s.id)}
											mail={mail.get(s.id)?.length}
											heat={heat.get(s.id)}
											born={arrived.has(s.id) && !handed.has(s.id)}
											look={looks.get(s.id)}
											onFocus={setStop}
											onPeek={onPeek}
											onSelect={onSelectFigure}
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
			{peeked && createPortal(<Peek s={peeked} rows={rows} mail={mail.get(peeked.id)?.length} names={names} place={placePeek} />, document.body)}
			<div className="notes">
				{/* Oldest first in the DOM, so that the newest lies on top of its pile. */}
				{notes.map((t) => {
					const plan = plans.get(t.id);
					if (!plan || t.state === "flying" || t.state === "winding") return null;
					const row = rows.find((r) => r.id === t.id) ?? null;
					const said = row ? delivery(rows, row) : null;
					// Work linked to an unanswered ask says its own state on the tape: the taker's claim, in place of the wait.
					const job = said === "awaiting reply" ? workOf(sessions, t.id) : null;
					const word = (job && claim(job.task.state!)) || (said === "replied" ? "Replied" : said === "awaiting reply" ? "Awaiting reply" : said === "seen" ? "Seen" : "Sent");
					const why = job?.task.state === "blocked" ? job.task.waiting_for || job.task.summary : "";
					return <Paper key={t.id} t={t} plan={plan} word={word} why={why} pointed={pointed?.id === t.id} answered={answered.has(t.id)} names={names} onPick={(id) => onSelect({ type: "message", id })} />;
				})}
			</div>
			<div className="air" aria-hidden="true">
				{notes.map((t) => {
					const plan = plans.get(t.id);
					return plan?.frames && t.state === "flying" ? <Plane key={t.id} time={t.age - t.wind} frames={plan.frames} kind={t.kind} air={t.air} /> : null;
				})}
				{view !== "state" && view !== "harness" && ties.length ? (
				<svg className="ties">
					{ties.map(({ from, to, spawn }, i) => {
						const a = boxes.get(from),
							b = boxes.get(to);
						if (!a || !b || a.shelf !== b.shelf) return null;
						const y = b.shelf + PLANK_MID,
							x1 = a.x + a.w / 2,
							x2 = b.x + b.w / 2;
						return (
							<g key={i}>
								<line className="tie-bed" x1={x1} y1={y} x2={x2} y2={y} />
								<line className={spawn ? "tie spawn" : "tie"} x1={x1} y1={y} x2={x2} y2={y} />
								<circle className="tie-dot" cx={x1} cy={y} r={2.6} />
								<circle className="tie-knot" cx={x1} cy={y} r={1.5} />
							</g>
						);
					})}
				</svg>
				) : null}
				{rallies.length ? (
					<svg className="rallies">
						{rallies.map((r) => (
							<path key={r.id} className="rally" d={r.d} />
					))}
					</svg>
				) : null}
			</div>
		</div>
	);
}

type PaperProps = { t: Note; plan: Plan; word: string; /** why the work is blocked, when it is */ why?: string; pointed: boolean; answered: boolean; names: (id: string) => string; onPick: (id: string) => void };

/**
 * A note that has landed. The button sits where the note hangs, so that is where it is clicked and focused; the paper
 * inside unfolds from its tape. Caught, it first comes down from the figure's hand, still folded. The name on it is
 * the sender's: the figure above it is whom it is for.
 */
function Paper({ t, plan, word, why, pointed, answered, names, onPick }: PaperProps) {
	const el = useRef<HTMLButtonElement>(null);
	const { w, end, carry } = plan;
	useLayoutEffect(() => {
		// A note mounts as it is caught, and is carried once; one that nothing caught slides out of the inbox instead.
		if (t.state !== "catching" || !el.current || calm()) return;
				if (!carry) {
					el.current.animate([{ transform: "scale(0.6, 0.12)", opacity: 0.3 }, { transform: "none" }], { duration: CATCH_MS, easing: "ease-out" });
					return;
				}
		const held = "translate(" + carry[0].toFixed(1) + "px, " + carry[1].toFixed(1) + "px) scale(0.3, 0.5)";
		el.current.animate([{ transform: held }, { transform: held, offset: 0.16 }, { transform: "none" }], { duration: CATCH_MS, easing: "ease-in-out" });
	}, []); // eslint-disable-line react-hooks/exhaustive-deps -- once, where the note mounts
	return (
		<button
			type="button"
			className="note"
			data-state={t.state}
			data-point={pointed || undefined}
			data-gone={plan.gone || undefined}
			data-slot={plan.slot || undefined}
			data-answered={answered || undefined}
			style={{ width: w, left: end[0], top: end[1] }}
			aria-label={t.kind + ": " + names(t.from) + " to " + names(t.to) + ", " + word + (why ? ", " + why : "")}
			onClick={() => onPick(t.id)}
		>
			<span className="paper" data-word={word} data-kind={t.kind}>
				<i className="tape" aria-hidden="true" />
				<span className="who">
					<i className="dot" data-kind={t.kind} />
					<span className="from">{names(t.from)}</span>
					{/* Keyed by the word, so that a word that comes later lands like a stamp. */}
					<span className="word" key={word}>
						{word}
					</span>
				</span>
				<span className="prev">{t.preview || "No text"}</span>
			</span>
		</button>
	);
}

/**
 * The paper plane in flight, a dotted trail behind it and two lines of speed where it left the hand. It picks up its
 * path wherever the message is in its flight: time is how far into it, in ms, and air how long it takes.
 */
function Plane({ time, frames, kind, air }: { time: number; frames: Frame[]; kind: Note["kind"]; air: number }) {
	const els = useRef<(HTMLSpanElement | null)[]>([]);
	const key = JSON.stringify(frames);
	const steps = useMemo(
		() =>
			frames.map((f) => ({
				offset: f.at,
				transform: "translate(" + (f.x - PLANE[0]).toFixed(1) + "px, " + (f.y - PLANE[1]).toFixed(1) + "px) rotate(" + f.r.toFixed(1) + "deg) scale(1, " + (Math.abs(f.r) > 90 ? -1 : 1) + ")",
			})),
		[key], // eslint-disable-line react-hooks/exhaustive-deps -- the key carries the whole path
	);
	useLayoutEffect(() => {
		const runs = els.current.map((el, i) => {
			if (!el) return null;
			const anim = el.animate(
				i ? steps.map((s) => ({ ...s, transform: s.transform + " scale(0.4)" })) : steps,
				{ duration: air, fill: "both" },
			);
			anim.currentTime = Math.min(time, air) - i * 55;
			return anim;
		});
		return () => runs.forEach((a) => a?.cancel());
	}, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- the key carries the whole path
	return (
		<span className={"plane " + kind}>
			{[1, 2, 3].map((i) => (
				<span key={i} className="trail" ref={(el) => {
					els.current[i] = el;
				}} />
			))}
			<span className="dart" ref={(el) => {
					els.current[0] = el;
				}}>
				<svg viewBox="0 0 18 12" width="18" height="12">
					<path d="M0 6.4 18 0 12.4 12 8.6 7.8z" fill="#fff" stroke="#17314b" strokeWidth="1" strokeLinejoin="round" />
					<path d="M8.6 7.8 18 0" stroke="#17314b" strokeWidth=".9" />
					<path className="keel" d="M0 6.4 8.6 7.8 12.4 12z" />
				</svg>
				<i className="puff" aria-hidden="true" />
			</span>
		</span>
	);
}
