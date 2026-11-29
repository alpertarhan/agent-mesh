

export type AgentType = Node<{ session: Session; dim: boolean; flag: boolean; point: boolean; blip: boolean; float: boolean; about: string; lead: string; reports: number }, "agent">;
/** A rack of the Harness layout and what its housings report. */
export type RackType = Node<{ rack: Rack; busy: number; waiting: number; quiet: number; dim: boolean }, "rack" | "plate">;
type BoardNode = AgentType | RackType;
export type Tone = "" | "hot" | "dim";
/** A cable or trace as drawn: its path and where the ferrules point. */
export type Path = { d: string; curve: Curve; exits: [number, number]; vertical: boolean };
import {
	Background,
	BackgroundVariant,
	Panel,
	ReactFlow,
	useNodesState,
	useReactFlow,
	type Edge,
	type Node,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { useEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { IconArrange, IconFit } from "../icons";
import {
	NODE_H,
	NODE_W,
	PLATE_H,
	PRESETS,
	arrange,
	along,
	curve,
	exits,
	glideEase,
	glidePlan,
	harnessPlates,
	leads,
	pairKey,
	pathD,
	pendingAsks,
	placeSleeve,
	pointAt,
	rackRoute,
	route,
	seats,
	toMs,
	type Seat,
	type Cable,
	type Curve,
	type Preset,
	type Pt,
	type Rack,
	type Rect,
	type Sleeve,
} from "../layout";
import {
	harnessOf,
	kind,
	levelOf,
	stateOf,
	unanswered,
	type Kind,
	type Selection,
	type Session,
	type Snapshot,
	type Traffic,
} from "../model";
import { AgentNode, descId } from "./AgentNode";
import { CableEdge, cableLabel } from "./CableEdge";
import { Key } from "./Key";
import { RackFrame, RackPlate } from "./Rack";
import { TraceEdge } from "./TraceEdge";
import { usePulses, type Pulse } from "./usePulses";

const nodeTypes = { agent: AgentNode, rack: RackFrame, plate: RackPlate };
const edgeTypes = { cable: CableEdge, trace: TraceEdge };
const count = (c: Cable, k: Kind) =>
	k === "ask" ? c.asks : k === "reply" ? c.replies : c.sends;
/** The label of a cable's newest message, and the room reserved for it. */
export type SleeveAt = Sleeve & { w: number; quiet?: boolean; front?: boolean };
export type CableData = Path & {
	cable: Cable;
	tone: Tone;
	pulses: Pulse[];
	names: Record<string, string>;
	onPick: (id: string) => void;
	/** Absent once the label has no room or has gone quiet. */
	sleeve: SleeveAt | null;
	/** Unanswered asks waiting at each end: [at a, at b]. */
	waiting: [number, number];
	/** When the oldest of them was sent (ms), per end; 0 for none. */
	since: [number, number];
	/** The plug at each end sits withdrawn: that housing is known by its mailbox only. */
	out: [boolean, boolean];
};
export type TraceData = Omit<Path, "curve"> & { tone: Tone };
export type CableType = Edge<CableData, "cable">;
export type TraceType = Edge<TraceData, "trace">;
export type EdgeType = CableType | TraceType;
type FlowProps = ComponentProps<typeof ReactFlow<BoardNode, EdgeType>>;
type Hover = { type: "agent"; id: string } | { type: "cable"; key: string } | null;

/** What the accessible name of a housing says about how far the daemon reaches it. */
const LEVEL_SAYS = {
	mailbox: () => "not connected, messages queue up",
	linked: () => "no signal from its harness",
	observed: stateOf,
};

/** Dragged housings stay where the user put them, per layout; Arrange returns to the layout. */
const positionsKey = (preset: Preset) => `studio.positions.${preset}`;
const PRESET_KEY = "studio.preset";
const GLIDE_MS = 640;
/** A landed label stays on its cable for this long; at most this many show at once. */
const SLEEVE_MS = 20000;
const SLEEVES = 3;
const FADE_MS = 320;
const SLEEVE_H = 28;
/** The narrowest resting label: about 24 characters of the preview at 14px. */
const SLEEVE_MIN = 210;
/** A cable's route: in a rack room it follows the seats, through the gaps or out and over the room; elsewhere the open field. Fit and the drawing share it. */
const cableRoute = (pa: Pt | undefined, pb: Pt | undefined, a: string, b: string, housings: Pt[], racks: Rack[], seatOf: Map<string, Seat>) =>
	pa && pb ? (racks.length ? rackRoute(pa, pb, seatOf.get(a), seatOf.get(b), racks) : null) ?? route(pa, pb, housings) : null;
/** Fit never zooms out below this: a bigger cluster is centred and the board pans. */
const MIN_FIT = 0.86;
/** What the tray covers on the right of the free rectangle when it opens: its width and the 12px beside it. */
const TRAY_W = 360 + 12;
const read = (key: string): unknown => {
	try {
		return JSON.parse(localStorage.getItem(key) ?? "null");
	} catch {
		return null;
	}
};
/** The same curve seen in a mirror: lets a label try the other side of its cable. */
const flipped = (c: Curve, boxes: Pt[], taken: Rect[]) => ({
	curve: c.map((p) => ({ x: p.x, y: -p.y })) as Curve,
	boxes: boxes.map((p) => ({ x: p.x, y: -p.y - NODE_H })),
	taken: taken.map((r) => ({ x: r.x, y: -r.y - r.h, w: r.w, h: r.h })),
});
/** A free spot above a label's cable, or below it. */
function sleeveSpot(c: Curve, w: number, side: 1 | -1, boxes: Pt[], taken: Rect[], within: Rect | undefined): Sleeve | null {
	const above = placeSleeve(c, w, SLEEVE_H, side, boxes, taken, within);
	if (above) return above;
	const m = flipped(c, boxes, taken);
	const mirror = within && { x: within.x, y: -within.y - within.h, w: within.w, h: within.h };
	const below = placeSleeve(m.curve, w, SLEEVE_H, side, m.boxes, m.taken, mirror);
	return below && { ...below, y: -below.y };
}
/** The middle of a cubic, where a label goes when nothing else is free. */
const mid = ([p0, p1, p2, p3]: Curve): Pt => ({
	x: (p0.x + 3 * p1.x + 3 * p2.x + p3.x) / 8,
	y: (p0.y + 3 * p1.y + 3 * p2.y + p3.y) / 8,
});

/** When each message first reached Studio. Labels age from that moment, not from the broker's stamp. */
function useArrivals(traffic: Traffic[]) {
	const arrivals = useRef(new Map<string, number>());
	for (const t of traffic)
		if (!arrivals.current.has(t.id)) arrivals.current.set(t.id, performance.now());
	return arrivals;
}
/** Re-renders when the next label starts or finishes fading. */
function useClock(times: number[]) {
	const [now, setNow] = useState(() => performance.now());
	const next = times.reduce((m, t) => (t > now && t < m ? t : m), Infinity);
	useEffect(() => {
		if (!Number.isFinite(next)) return;
		const id = setTimeout(() => setNow(performance.now()), next - performance.now() + 16);
		return () => clearTimeout(id);
	}, [next]);
	return now;
}
/** Agents that just confirmed seeing a message: their housing blinks once. */
function useBlips(traffic: Traffic[] | null) {
	const [blips, setBlips] = useState<Set<string>>(new Set());
	const before = useRef<Map<string, string | undefined> | null>(null);
	useEffect(() => {
		if (!traffic) return; // retained history blinks for nothing
		const seen = new Map(traffic.map((t) => [t.id, t.seen_at]));
		const was = before.current;
		before.current = seen;
		// Retained history blinks for nothing.
		const fresh = was ? traffic.filter((t) => t.seen_at && !was.get(t.id)) : [];
		if (!fresh.length) return;
		const add = new Set(fresh.map((t) => t.to));
		setBlips((b) => new Set([...b, ...add]));
		// Deliberately not cleaned up: an earlier blink must still end on time.
		setTimeout(
			() => setBlips((b) => new Set([...b].filter((id) => !add.has(id)))),
			900,
		);
	}, [traffic]);
	return blips;
}

type Props = {
	/** on screen */
	snapshot: Snapshot | null;
	/** newest, undelayed: pulses leave from here; null before the first snapshot */
	inflow: Traffic[] | null;
	links: Cable[];
	/** false while held or offline: nothing travels */
	flowing: boolean;
	selection: Selection;
	query: string;
	filter: "all" | Kind;
	/** "" shows every harness; another housings are dimmed */
	harness: string;
	/** Agents with an unanswered ask or a blocked task. */
	need: Set<string>;
	/** Only those housings stay lit, with an amber rim. */
	needOnly: boolean;
	/** The message whose feed row is pointed at or focused: its cable and both housings light, steadily. */
	pointed: Traffic | null;
	/** The tape's height: the free rectangle changes with it and the board refits. */
	tape: string;
	onSelect: (s: Selection) => void;
};

export function MeshBoard({ snapshot, inflow, links, flowing, selection, query, filter, harness, need, needOnly, pointed, tape, onSelect }: Props) {
	const rf = useReactFlow();
	const [nodes, setNodes, onNodesChange] = useNodesState<AgentType>([]);
	const [hover, setHover] = useState<Hover>(null);
	const [far, setFar] = useState(false);
	/** the housing key is open: cable labels step aside */
	const [keyOpen, setKeyOpen] = useState(false);
	/** housings are in flight, or the camera is: labels wait for both */
	const [gliding, setGliding] = useState(false);
	const [moving, setMoving] = useState(false);
	/** the camera at rest: labels are placed against what it shows */
	const [camera, setCamera] = useState({ x: 0, y: 0, zoom: 1 });
	const [preset, setPresetState] = useState<Preset>(
		() => PRESETS.find((p) => p.id === read(PRESET_KEY))?.id ?? "flow",
	);
	const setPreset = (p: Preset) => {
		localStorage.setItem(PRESET_KEY, JSON.stringify(p));
		setPresetState(p);
	};
	const sessions = useMemo(() => snapshot?.sessions, [snapshot]);
	const traffic = useMemo(() => snapshot?.traffic ?? [], [snapshot]);
	const replay =
		(selection?.type === "message" ? traffic.find((t) => t.id === selection.id) : undefined) ?? null;
	const pulses = usePulses(inflow, links, flowing, replay);
	const byId = useMemo(() => new Map(sessions?.map((s) => [s.id, s] as const)), [sessions]);
	// The layout reads camelCase; the snapshot carries reports_to.
	const laid = useMemo(() => sessions?.map((s) => ({ id: s.id, harness: s.harness, parent: s.parent, reportsTo: s.reports_to })), [sessions]);
	/** Session to its lead, and lead to its direct reports (in snapshot order). */
	const lead = useMemo(() => leads(laid ?? []), [laid]);
	const leadKey = useMemo(() => [...lead].join("\u0000"), [lead]);
	const team = useMemo(() => {
		const out = new Map<string, string[]>();
		for (const [id, l] of lead) (out.get(l) ?? out.set(l, []).get(l)!).push(id);
		return out;
	}, [lead]);
	const arrivals = useArrivals(traffic);
	const blips = useBlips(snapshot ? traffic : null);
	const pending = useMemo(() => pendingAsks(traffic), [traffic]);
	const oldest = useMemo(() => {
		const out = new Map<string, number>();
		for (const t of unanswered(traffic)) {
			const k = t.from + "\u0000" + t.to;
			out.set(k, Math.min(out.get(k) ?? Infinity, toMs(t.at)));
		}
		return out;
	}, [traffic]);
	// The newest labels rest on their cables for a while, then fade.
	const resting = useMemo(
		() =>
			[...links]
				.sort((x, y) => toMs(y.recent[0]!.at) - toMs(x.recent[0]!.at))
				.slice(0, SLEEVES),
		[links],
	);
	const now = useClock(
		resting.flatMap((c) => {
			const born = arrivals.current.get(c.recent[0]!.id) ?? 0;
			return [born + SLEEVE_MS, born + SLEEVE_MS + FADE_MS];
		}),
	);

	// Housings glide to the place the layout gives them.
	const anim = useRef(0);
	const latest = useRef(nodes);
	latest.current = nodes;
	const glide = (to: Map<string, Pt>, ms = GLIDE_MS) => {
		const mine = ++anim.current;
		const from = new Map(latest.current.map((n) => [n.id, n.position] as const));
		const going = new Set([...to].filter(([id, q]) => from.has(id) && (from.get(id)!.x !== q.x || from.get(id)!.y !== q.y)).map(([id]) => id));
		if (!going.size) {
			setGliding(false);
			return;
		}
		const put = (at: Map<string, Pt>) =>
			setNodes((ns) =>
				ns.map((n) => {
					// A housing under the pointer is the user's to move.
					const q = going.has(n.id) && !n.dragging ? at.get(n.id) : undefined;
					return q ? { ...n, position: q } : n;
				}),
			);
		if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
			put(to);
			setGliding(false);
			return;
		}
		// Each housing has its own lane and start (glidePlan), so they do not pile up in the middle.
		const plan = glidePlan(from, to);
		setGliding(true);
		const start = performance.now();
		const step = () => {
			if (anim.current !== mine) return; // a newer layout took over
			const t = Math.min(1, (performance.now() - start) / ms);
			put(plan(t));
			if (t < 1) requestAnimationFrame(step);
			else setGliding(false);
		};
		step();
	};

	// Housings have fixed sizes, so the view is fitted from their boxes, not from measurements.
	const frame = useRef<HTMLDivElement>(null);
	const free = useRef<HTMLDivElement>(null);
	/** The free rectangle between rail and tape, in the board's own pixels. */
	const freeRect = (): Rect | null => {
		const box = frame.current?.getBoundingClientRect();
		const f = free.current?.getBoundingClientRect();
		return box && f ? { x: f.left - box.left, y: f.top - box.top, w: f.width, h: f.height } : null;
	};
	const touched = useRef(false);
	const racksNow = useRef<Rack[]>([]);
	const seatsNow = useRef(new Map<string, Seat>());
	const linksNow = useRef(links);
	linksNow.current = links;
	const fit = (duration = 0, list: { id: string; position: Pt }[] = latest.current) => {
		const area = freeRect();
		if (!area || !list.length) return;
		// One rule for every layout: the frame holds the housings, the racks and the whole extent of every drawn cable, so none runs under the tape.
		const boxes: Rect[] = [
			...list.map((n) => ({ x: n.position.x, y: n.position.y, w: NODE_W, h: NODE_H })),
			...racksNow.current.map((r) => ({ x: r.slot.x, y: r.slot.y, w: r.w, h: r.h })),
		];
		const at = new Map(list.map((n) => [n.id, n.position] as const));
		const housings = list.map((n) => n.position);
		for (const c of linksNow.current) {
			const r = cableRoute(at.get(c.a), at.get(c.b), c.a, c.b, housings, racksNow.current, seatsNow.current);
			if (!r) continue;
			const cv = curve(r);
			const pts = Array.from({ length: 13 }, (_, i) => pointAt(cv, i / 12));
			const x = Math.min(...pts.map((p) => p.x)) - 8,
				y = Math.min(...pts.map((p) => p.y)) - 8;
			boxes.push({ x, y, w: Math.max(...pts.map((p) => p.x)) + 8 - x, h: Math.max(...pts.map((p) => p.y)) + 8 - y });
		}
		if (matchMedia("(prefers-reduced-motion: reduce)").matches) duration = 0;
		touched.current = false;
		const minX = Math.min(...boxes.map((b) => b.x)),
			minY = Math.min(...boxes.map((b) => b.y)),
			w = Math.max(...boxes.map((b) => b.x + b.w)) - minX,
			h = Math.max(...boxes.map((b) => b.y + b.h)) - minY;
		// The cluster fills the free rectangle; below MIN_FIT it stays that size, centred, and the board pans.
		const zoom = Math.max(MIN_FIT, Math.min(1.25, area.w / w, area.h / h));
		void rf.setViewport(
			{
				x: area.x + area.w / 2 - (minX + w / 2) * zoom,
				y: area.y + area.h / 2 - (minY + h / 2) * zoom,
				zoom,
			},
			{ duration },
		);
	};
	const populated = nodes.length > 0;
	useEffect(() => {
		if (populated) requestAnimationFrame(() => fit());
	}, [populated]);
	// The board keeps fitting while the user has not panned or zoomed, when the window changes shape.
	// The tray floats over the board and changes nothing here.
	useEffect(() => {
		const box = free.current;
		if (!box) return;
		const observer = new ResizeObserver(() => {
			if (!touched.current) fit(250);
		});
		observer.observe(box);
		return () => observer.disconnect();
	}, []);
	// A change of tape height is the user's own: refit even after a pan.
	const tapeWas = useRef(tape);
	useEffect(() => {
		if (tapeWas.current === tape) return;
		tapeWas.current = tape;
		requestAnimationFrame(() => fit(250));
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [tape]);

	/**
	 * The camera follows the user's choice: housings the user picked come whole into the free rectangle, less the strip
	 * the tray covers when it opens, at the current zoom (never below MIN_FIT). Already whole and in view: nothing moves.
	 */
	const reveal = (list: string[], tray: boolean) => {
		const area = freeRect();
		const spots = list.map((id) => latest.current.find((n) => n.id === id)?.position).filter((p): p is Pt => !!p);
		if (!area || !spots.length) return;
		const vp = rf.getViewport();
		const zoom = Math.max(vp.zoom, MIN_FIT);
		const strip = tray && !matchMedia("(max-width: 900px)").matches ? TRAY_W : 0;
		const view = { x: area.x, y: area.y, w: area.w - strip, h: area.h };
		let box = {
			x: Math.min(...spots.map((p) => p.x)),
			y: Math.min(...spots.map((p) => p.y)),
			w: Math.max(...spots.map((p) => p.x)) + NODE_W - Math.min(...spots.map((p) => p.x)),
			h: Math.max(...spots.map((p) => p.y)) + NODE_H - Math.min(...spots.map((p) => p.y)),
		};
		// Too many to show together: the first one.
		if (box.w * zoom > view.w || box.h * zoom > view.h) box = { x: spots[0]!.x, y: spots[0]!.y, w: NODE_W, h: NODE_H };
		// A change of zoom keeps the middle of the housings where it is on screen.
		let x = vp.x + (box.x + box.w / 2) * (vp.zoom - zoom);
		let y = vp.y + (box.y + box.h / 2) * (vp.zoom - zoom);
		const left = x + box.x * zoom,
			right = x + (box.x + box.w) * zoom,
			top = y + box.y * zoom,
			bottom = y + (box.y + box.h) * zoom;
		if (left < view.x) x += view.x - left;
		else if (right > view.x + view.w) x -= right - (view.x + view.w);
		if (top < view.y) y += view.y - top;
		else if (bottom > view.y + view.h) y -= bottom - (view.y + view.h);
		if (zoom === vp.zoom && Math.abs(x - vp.x) < 0.5 && Math.abs(y - vp.y) < 0.5) return;
		const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
		void rf.setViewport({ x, y, zoom }, { duration: calm ? 0 : GLIDE_MS, ease: glideEase });
	};
	const followed = useRef("");
	useEffect(() => {
		const key = selection && selection.type !== "cable" ? selection.type + selection.id : "";
		if (key === followed.current) return;
		followed.current = key;
		if (!selection || selection.type === "cable") return;
		const m = selection.type === "message" ? traffic.find((t) => t.id === selection.id) : undefined;
		reveal(selection.type === "agent" ? [selection.id] : m ? [m.from, m.to] : [], true);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [selection]);
	// The need-you view brings the agents that need someone into sight.
	useEffect(() => {
		if (needOnly) reveal([...need], false);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [needOnly]);
	const ids = sessions?.map((s) => s.id).sort().join("\u0000");
	const wiring = [...new Set(links.flatMap((l) => [l.a, l.b]))].sort().join("\u0000");
	// The racks stand where the layout puts them, as the room's furniture: they change with the layout, not with a drag.
	const racks = useMemo(
		() => (preset === "harness" && sessions ? harnessPlates(laid!, links) : []),
		// eslint-disable-next-line react-hooks/exhaustive-deps
		[preset, ids, wiring],
	);
	racksNow.current = racks;
	const seatOf = useMemo(() => seats(racks), [racks]);
	seatsNow.current = seatOf;
	const placed = useRef(false);
	useEffect(() => {
		if (!sessions) {
			setNodes([]);
			placed.current = false;
			return;
		}
		const auto = arrange(laid!, links, preset);
		const saved = (read(positionsKey(preset)) ?? {}) as Record<string, Pt>;
		setNodes((prev) => {
			const kept = new Map(prev.map((n) => [n.id, n] as const));
			return sessions.map(
				(s) =>
					kept.get(s.id) ?? {
						id: s.id,
						type: "agent" as const,
						position: saved[s.id] ?? auto.get(s.id) ?? { x: 0, y: 0 },
						ariaLabel: s.name || s.id,
						data: { session: s, dim: false, flag: false, point: false, blip: false, float: false, about: "", lead: "", reports: 0 },
					},
			);
		});
		if (!placed.current) {
			placed.current = true;
			requestAnimationFrame(() => fit());
			return;
		}
		// Nobody has dragged a new housing: it starts where it belongs.
		const to = new Map(latest.current.map((n) => [n.id, saved[n.id] ?? auto.get(n.id) ?? n.position] as const));
		if (!touched.current)
			fit(
				GLIDE_MS,
				sessions.map((s) => ({ id: s.id, position: to.get(s.id) ?? auto.get(s.id) ?? { x: 0, y: 0 } })),
			);
		glide(to);
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [ids, wiring, preset, leadKey]);

	/** The agents a selection or hover throws light on. */
	const focus = useMemo(() => {
		const target = hover ?? selection;
		if (target?.type === "agent") {
			const l = lead.get(target.id);
			return new Set([target.id, ...(l ? [l] : []), ...(team.get(target.id) ?? [])]);
		}
		if (target?.type === "message") {
			const m = traffic.find((t) => t.id === target.id);
			return m ? new Set([m.from, m.to]) : null;
		}
		if (target?.type === "cable") {
			const c = links.find((l) => l.key === target.key);
			return c ? new Set([c.a, c.b]) : null;
		}
		return null;
	}, [hover, selection, traffic, links, lead, team]);
	const q = query.trim().toLowerCase();
	const dimmed = useMemo(() => {
		const out = new Set<string>();
		if (!sessions || (!focus && !q && !needOnly)) return out;
		for (const s of sessions) {
			const found =
				!q ||
				(s.name ?? s.id).toLowerCase().includes(q) ||
				s.id.toLowerCase().includes(q) ||
				traffic.some(
					(t) =>
						(t.from === s.id || t.to === s.id) &&
						!!t.preview?.toLowerCase().includes(q),
				);
			if ((focus && !focus.has(s.id)) || !found || (needOnly && !need.has(s.id))) out.add(s.id);
		}
		return out;
	}, [sessions, focus, q, traffic, needOnly, need]);

	const lit = pointed ? pairKey(pointed.from, pointed.to) : "";
	const tone = (c: Cable): Tone =>
		c.key === lit
			? "hot"
			: focus
			? focus.has(c.a) || focus.has(c.b)
				? "hot"
				: "dim"
			: q || needOnly
				? dimmed.has(c.a) && dimmed.has(c.b)
					? "dim"
					: ""
				: filter !== "all" && !count(c, filter)
					? "dim"
					: "";
	const edges = useMemo<EdgeType[]>(() => {
		const at = new Map(nodes.map((n) => [n.id, n.position] as const));
		const housings = nodes.map((n) => n.position);
		const boxes = housings;
		const names: Record<string, string> = {};
		for (const n of nodes) names[n.id] = n.data.session.name || n.id;
		const drawn = new Map<string, { path: Path; curve: Curve; side: 1 | -1 }>();
		/** The jacks and the curve between two housings, drawn once per pair. */
		const draw = (from: string, to: string) => {
			const key = pairKey(from, to);
			if (!drawn.has(key)) {
				const pa = at.get(from),
					pb = at.get(to);
				const r = cableRoute(pa, pb, from, to, housings, racks, seatOf);
				if (!r) return null;
				const c = curve(r);
				drawn.set(key, {
					path: { d: pathD(c), curve: c, exits: exits(c), vertical: r.vertical },
					curve: c,
					side: r.side,
				});
			}
			return drawn.get(key)!;
		};

		// Labels: the newest few while they are fresh, then whatever is pointed at or lit.
		const sleeves = new Map<string, SleeveAt>();
		// Where a label may not go: the faceplates of the racks, the ring of an unanswered ask with its age, and the labels that ride a packet.
		const taken: Rect[] = racks.map((r) => ({ x: r.slot.x, y: r.slot.y, w: r.w, h: PLATE_H }));
		for (const c of links) {
			const owed: [number, number] = [pending.get(c.b + "\u0000" + c.a) ?? 0, pending.get(c.a + "\u0000" + c.b) ?? 0];
			const g = owed[0] || owed[1] ? draw(c.a, c.b) : null;
			owed.forEach((n, end) => {
				if (!g || !n) return;
				const p = along(g.curve, 20, end === 1);
				taken.push({ x: p.x - 56, y: p.y - 26, w: 112, h: 52 });
			});
		}
		if (!matchMedia("(prefers-reduced-motion: reduce)").matches)
			for (const p of pulses) {
				const c = p.ghost ? undefined : links.find((l) => l.key === p.key);
				const g = c && draw(c.a, c.b);
				if (!g) continue;
				const w = Math.min(280, 40 + 7.5 * Math.min(46, p.preview.length));
				for (const t of [0.15, 0.3, 0.45, 0.6, 0.75, 0.9]) {
					const pt = pointAt(g.curve, t);
					taken.push(g.path.vertical ? { x: pt.x + 14, y: pt.y - 15, w, h: 30 } : { x: pt.x - w / 2, y: pt.y - (p.forward ? 58 : 86) - 30, w, h: 30 });
				}
			}
		const still = !gliding && !moving && !keyOpen;
		// A resting label lies wholly inside the free rectangle, 8px to spare.
		const vp = camera;
		const area = freeRect();
		const edge = 8 / vp.zoom;
		const within = area
			? {
					x: (area.x - vp.x) / vp.zoom + edge,
					y: (area.y - vp.y) / vp.zoom + edge,
					w: area.w / vp.zoom - 2 * edge,
					h: area.h / vp.zoom - 2 * edge,
				}
			: undefined;
		const put = (c: Cable, forced: boolean) => {
			const g = draw(c.a, c.b);
			if (!g || sleeves.has(c.key)) return;
			// While a packet rides the cable its label travels with it, and it waits for the board to be still.
			if (pulses.some((p) => p.key === c.key) || !still) return;
			const last = c.recent[0]!;
			const full = Math.min(330, 30 + 7.8 * Math.min(last.preview?.length ?? 0, 42));
			// A narrow gap gets a shorter label, never one under about 24 characters: the feed carries the preview.
			for (const w of [full, 230, SLEEVE_MIN].filter((x, i) => i === 0 || x < full)) {
				const spot = sleeveSpot(g.curve, w, g.side, boxes, taken, within);
				if (!spot) continue;
				sleeves.set(c.key, { ...spot, w });
				taken.push({ x: spot.x - w / 2, y: spot.y - SLEEVE_H / 2, w, h: SLEEVE_H });
				return;
			}
			if (forced) {
				// Nothing was free: it goes over the middle and in front. Between two rows it sits beside its cable, in the gap, clear of both housings and of the ask's ring.
				const m = mid(g.curve);
				const w = Math.min(full, 230);
				sleeves.set(c.key, g.path.vertical ? { x: m.x - w / 2 - 16, y: m.y, vertical: false, side: g.side, w, front: true } : { x: m.x, y: m.y - SLEEVE_H / 2 - 12, vertical: false, side: g.side, w, front: true });
			}
		};
		for (const c of resting) {
			const born = arrivals.current.get(c.recent[0]!.id) ?? now;
			if (now >= born + SLEEVE_MS + FADE_MS) continue;
			put(c, false);
			const s = sleeves.get(c.key);
			if (s && (now >= born + SLEEVE_MS || !still)) s.quiet = true;
		}
		const lit = new Set<string>();
		if (hover?.type === "cable") lit.add(hover.key);
		if (selection?.type === "cable") lit.add(selection.key);
		if (selection?.type === "message") {
			const m = traffic.find((t) => t.id === selection.id);
			if (m) lit.add(pairKey(m.from, m.to));
		}
		const around = hover?.type === "agent" ? hover.id : selection?.type === "agent" ? selection.id : null;
		if (around) for (const c of links) if (c.a === around || c.b === around) lit.add(c.key);
		for (const key of lit) {
			const c = links.find((l) => l.key === key);
			if (c) put(c, true);
			const s = sleeves.get(key);
			if (s) {
				s.quiet = !still;
				s.front = true;
			}
		}

		const cabled = new Set(links.map((c) => c.key));
		// Who spawned whom, for pairs that carry no cable yet.
		const traces: TraceType[] = (sessions ?? []).flatMap((s): TraceType[] => {
			const up = lead.get(s.id);
			if (!up || cabled.has(pairKey(s.id, up))) return [];
			// Teams shows every trace; the other layouts only the family in focus.
			if (preset !== "teams" && !(focus?.has(up) && focus.has(s.id))) return [];
			const g = draw(up, s.id);
			if (!g) return [];
			const dim = focus
				? focus.has(up) && focus.has(s.id)
					? ""
					: "dim"
				: q || needOnly
					? dimmed.has(up) && dimmed.has(s.id)
						? "dim"
						: ""
					: "";
			return [
				{
					id: "trace:" + s.id,
					type: "trace",
					source: up,
					target: s.id,
					interactionWidth: 0,
					focusable: false,
					data: { ...g.path, tone: dim },
				},
			];
		});
		const cables: CableType[] = links.flatMap((c): CableType[] => {
			const g = draw(c.a, c.b);
			if (!g) return [];
			const picked = selection?.type === "cable" && selection.key === c.key;
			return [
				{
					id: c.key,
					type: "cable",
					source: c.a,
					target: c.b,
					sourceHandle: "out",
					targetHandle: "in",
					selected: picked,
					ariaLabel: cableLabel(c, names),
					// Clickable, not a Tab stop: each housing carries what its cables say.
					domAttributes: { tabIndex: -1 },
					interactionWidth: 0,
					// Drawn above the rest while a packet takes it or it is pointed at.
					zIndex: pulses.some((p) => p.key === c.key) ? 2 : picked || hover?.type === "cable" && hover.key === c.key ? 1 : 0,
					data: {
						...g.path,
						cable: c,
						tone: tone(c),
						pulses: pulses.filter((p) => p.key === c.key),
						names,
						onPick: (id: string) => onSelect({ type: "message", id }),
						sleeve: sleeves.get(c.key) ?? null,
						waiting: [pending.get(c.b + "\u0000" + c.a) ?? 0, pending.get(c.a + "\u0000" + c.b) ?? 0],
						since: [oldest.get(c.b + "\u0000" + c.a) ?? 0, oldest.get(c.a + "\u0000" + c.b) ?? 0],
						out: [c.a, c.b].map((id) => !!byId.get(id) && levelOf(byId.get(id)!) === "mailbox") as [boolean, boolean],
					},
				},
			];
		});
		return [...traces, ...cables];
	}, [nodes, links, focus, q, dimmed, filter, selection, hover, pulses, onSelect, traffic, pending, oldest, resting, now, gliding, moving, camera, racks, seatOf, keyOpen, byId, needOnly, lit, preset, lead]);

	/** What each housing's cables say, for screen readers: the cables themselves are not Tab stops. */
	const abouts = useMemo(() => {
		const out = new Map<string, string>();
		const name = (id: string) => byId.get(id)?.name || id;
		for (const s of sessions ?? []) {
			const mine = links
				.filter((c) => c.a === s.id || c.b === s.id)
				.map((c) => ({ who: name(c.a === s.id ? c.b : c.a), n: c.asks + c.replies + c.sends }))
				.sort((x, y) => y.n - x.n || (x.who < y.who ? -1 : 1));
			if (mine.length)
				out.set(s.id, `Talks to ${mine.map((m) => `${m.who} (${m.n} message${m.n === 1 ? "" : "s"})`).join(", ")}.`);
			const up = lead.get(s.id);
			if (up) out.set(s.id, [`Reports to ${name(up)}.`, out.get(s.id)].filter(Boolean).join(" "));
		}
		return out;
	}, [sessions, links, byId, lead]);
	const view = useMemo<BoardNode[]>(
		() => [
			...nodes.map((n): AgentType => {
				const session = byId.get(n.id) ?? n.data.session;
				const name = session.name || n.id;
				const about = abouts.get(n.id) ?? "";
				return {
					...n,
					selected: selection?.type === "agent" && selection.id === n.id,
					ariaLabel: `${name}, ${session.harness ?? "agent"}, ${LEVEL_SAYS[levelOf(session)](session)}, ${session.queued} queued`,
					zIndex: gliding ? 10 : 0,
					domAttributes: about ? { "aria-describedby": descId(n.id) } : undefined,
					data: { session, dim: dimmed.has(n.id) || (!!harness && harnessOf(session) !== harness), flag: needOnly && need.has(n.id), point: !!pointed && (pointed.from === n.id || pointed.to === n.id), blip: blips.has(n.id), float: gliding, about, lead: lead.has(n.id) ? byId.get(lead.get(n.id)!)?.name || lead.get(n.id)! : "", reports: team.get(n.id)?.length ?? 0 },
				};
			}),
			...racks.flatMap(
				(r): RackType[] => {
					const mine = r.ids.map((id) => byId.get(id)).filter((x): x is Session => !!x);
					const data = {
						rack: r,
						busy: mine.filter((x) => levelOf(x) === "observed" && stateOf(x) === "busy").length,
						waiting: mine.filter((x) => levelOf(x) === "observed" && stateOf(x) === "waiting").length,
						quiet: mine.filter((x) => levelOf(x) !== "observed").length,
						dim: !!harness && r.label !== harness,
					};
					// The room's furniture, out of the pointer's and the keyboard's way: the frame under the cables, the faceplate over them.
					const still = { draggable: false, selectable: false, focusable: false, connectable: false, deletable: false, domAttributes: { "aria-hidden": true } };
					return [
						{ id: "rack:" + r.key, type: "rack", position: r.slot, data, width: r.w, height: r.h, zIndex: -1, ...still },
						{ id: "plate:" + r.key, type: "plate", position: { x: r.slot.x + 6, y: r.slot.y + 4 }, data, width: r.w - 12, height: PLATE_H - 6, zIndex: 3, ...still },
					];
				},
			),
		],
		[nodes, byId, selection, dimmed, blips, gliding, abouts, harness, racks, need, needOnly, pointed],
	);

	const onNodeClick: FlowProps["onNodeClick"] = (_, n) => onSelect({ type: "agent", id: n.id });
	const onEdgeClick: FlowProps["onEdgeClick"] = (_, e) => onSelect({ type: "cable", key: e.id });
	const onMoveEnd: FlowProps["onMoveEnd"] = (event, viewport) => {
		// A null event means the view moved by fitting, not by the user.
		if (event) touched.current = true;
		setFar(viewport.zoom < 0.5);
		setCamera(viewport);
		setMoving(false);
	};
	const arrangeAll = () => {
		if (!sessions) return;
		localStorage.removeItem(positionsKey(preset));
		const auto = arrange(laid!, links, preset);
		fit(GLIDE_MS, sessions.map((s) => ({ id: s.id, position: auto.get(s.id) ?? { x: 0, y: 0 } })));
		glide(auto);
	};

	// Enter or Space on a focused housing selects it and opens its tray.
	const onKeyDown = (e: React.KeyboardEvent) => {
		if (e.key !== "Enter" && e.key !== " ") return;
		const node = e.target instanceof HTMLElement && e.target.classList.contains("react-flow__node-agent") ? e.target : null;
		if (!node?.dataset.id) return;
		e.preventDefault();
		onSelect({ type: "agent", id: node.dataset.id });
	};
	return (
		<div ref={frame} className="board" data-zoom={far ? "far" : undefined} data-gliding={gliding || undefined} onKeyDown={onKeyDown}>
			<div ref={free} className="free" aria-hidden="true" />
			<ReactFlow<BoardNode, EdgeType>
				nodes={view}
				edges={edges}
				nodeTypes={nodeTypes}
				edgeTypes={edgeTypes}
				onNodesChange={onNodesChange as FlowProps["onNodesChange"]}
				onNodeClick={onNodeClick}
				onEdgeClick={onEdgeClick}
				onPaneClick={() => onSelect(null)}
				onNodeMouseEnter={(_, n) => setHover({ type: "agent", id: n.id })}
				onNodeMouseLeave={() => setHover(null)}
				onEdgeMouseEnter={(_, e) => setHover({ type: "cable", key: e.id })}
				onEdgeMouseLeave={() => setHover(null)}
				onNodeDragStop={(_, n) => {
					const key = positionsKey(preset);
					localStorage.setItem(key, JSON.stringify({ ...(read(key) ?? {}), [n.id]: n.position }));
				}}
				onMoveStart={() => setMoving(true)}
				onMoveEnd={onMoveEnd}
				minZoom={0.15}
				maxZoom={2.2}
				nodesConnectable={false}
				zoomOnDoubleClick={false}
				selectNodesOnDrag={false}
				nodeDragThreshold={4}
				deleteKeyCode={null}
				proOptions={{ hideAttribution: true }}
			>
				<Background variant={BackgroundVariant.Dots} gap={26} size={1.5} color="#244f68" />
				{populated && (
				<Panel position="top-right" className="board-tools">
					<div className="seg" role="group" aria-label="Layout">
						{PRESETS.map((p) => (
							<button key={p.id} type="button" aria-pressed={preset === p.id} title={p.hint} onClick={() => setPreset(p.id)}>
								{p.label}
							</button>
						))}
					</div>
					<button type="button" className="btn" onClick={() => fit(350)}>
						<IconFit /> Fit
					</button>
					<button type="button" className="btn" onClick={arrangeAll}>
						<IconArrange /> Arrange
					</button>
					<Key open={keyOpen} onOpen={setKeyOpen} />
				</Panel>
				)}
			</ReactFlow>
		</div>
	);
}
