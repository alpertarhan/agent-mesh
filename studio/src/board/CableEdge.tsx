import { EdgeLabelRenderer, type EdgeProps } from "@xyflow/react";
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from "react";
import { toMs, type Cable, type Pt } from "../layout";
import { clock, kind, type Kind } from "../model";
import { TRAVEL_MS } from "../useStudio";
import type { CableData, CableType } from "./MeshBoard";
import type { Pulse } from "./usePulses";

/** How long a cable stays lit after the packet it carried has docked. */
const COOL_MS = 2200;
const ferrule = (
	<>
		<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
		<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
	</>
);
const FALLBACK: CableData = {
	d: "",
	exits: [0, 180],
	vertical: false,
	cable: { key: "", a: "", b: "", asks: 0, replies: 0, sends: 0, recent: [{ id: "", from: "", to: "", at: 0 }] },
	tone: "",
	pulses: [],
	names: {},
	onPick: () => {},
	sleeve: null,
	waiting: [0, 0],
	since: [0, 0],
	out: [false, false],
};

/** "48s", "4m", "1h 20m": how long an ask has waited. */
export function waited(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	return m < 60 ? `${m}m` : `${Math.floor(m / 60)}h ${m % 60}m`;
}
/** The cable's name for screen readers and tooltips: its pair, its message count and its newest message. */
export function cableLabel(c: Cable, names: Record<string, string>): string {
	const n = c.asks + c.replies + c.sends;
	const ago = Math.max(0, Date.now() - toMs(c.recent[0]!.at));
	const when = ago < 60000 ? `${Math.floor(ago / 1000)} s` : ago < 3600000 ? `${Math.floor(ago / 60000)} min` : `${Math.floor(ago / 3600000)} h`;
	return `Cable: ${names[c.a]} to ${names[c.b]} · ${n} message${n === 1 ? "" : "s"}, newest ${when} ago · last was ${/^[aeiou]/.test(kind(c.recent[0]!)) ? "an" : "a"} ${kind(c.recent[0]!)}`;
}
/** Where the path starts and ends, and where an unanswered ask waits at each end. */
type Geometry = { len: number; a: Pt; b: Pt; wait: [Pt, Pt] | null };
const at = (el: SVGPathElement, dist: number): Pt => {
	const p = el.getPointAtLength(dist);
	return { x: p.x, y: p.y };
};

export function CableEdge({ data, selected }: EdgeProps<CableType>) {
	const { d, exits, vertical, cable, pulses, names, tone, onPick, sleeve, waiting, since, out } = data ?? FALLBACK;
	const last = cable.recent[0]!;
	const stamp = typeof last.at === "string" ? last.at : "";
	const latest = kind(last);

	// A cable is dark at rest. It lights while a packet takes it and cools behind it.
	const head = pulses.at(-1);
	const [cool, setCool] = useState<{ kind: Kind; at: number } | null>(null);
	useEffect(() => {
		if (!head) return;
		setCool({ kind: head.kind, at: head.at });
		// Deliberately not cleaned up: an earlier packet must still cool down on time.
		setTimeout(
			() => setCool((c) => (c?.at === head.at ? null : c)),
			head.at + TRAVEL_MS + COOL_MS - performance.now(),
		);
	}, [head]);

	// Ages of waiting asks move on their own clock; nothing else about the cable does.
	const owed = waiting[0] > 0 || waiting[1] > 0;
	const [wall, setWall] = useState(Date.now);
	useEffect(() => {
		if (!owed) return;
		setWall(Date.now());
		const id = setInterval(() => setWall(Date.now()), 5000);
		return () => clearInterval(id);
	}, [owed]);

	const path = useRef<SVGPathElement>(null);
	const [geo, setGeo] = useState<Geometry | null>(null);
	useLayoutEffect(() => {
		const el = path.current;
		if (!el || !d) return;
		try {
			const len = el.getTotalLength();
			setGeo({
				len,
				a: at(el, 0),
				b: at(el, len),
				// An ask waiting for its answer sits just inside the receiver's jack.
				wait: waiting[0] || waiting[1] ? [at(el, 20), at(el, len - 20)] : null,
			});
		} catch {
			setGeo(null);
		}
	}, [d, waiting]);
	const len = geo?.len ?? 0;
	const a = geo?.a ?? { x: 0, y: 0 };
	const b = geo?.b ?? { x: 0, y: 0 };
	const heads = useRef(new Map<string, SVGGElement>());
	const rides = useRef(new Map<string, HTMLDivElement>());
	// Reduced motion places a packet at its end at once; the feed carries its text.
	const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
	const tails = useRef(new Map<string, SVGPathElement>());
	const set =
		<T,>(map: Map<string, T>, key: string) =>
		(el: T | null) => {
			if (el) map.set(key, el);
			else map.delete(key);
		};

	// THE PULSE: one frame loop per cable, only while packets travel on it.
	useEffect(() => {
		if (!pulses.length || !len) return;
		const place = (p: Pulse, t: number) => {
			const el = path.current;
			if (!el) return;
			const u = Math.max(0, t); // a replay waits for its moment at the sender's jack
			const eased = u * u * (3 - 2 * u);
			const dist = p.forward ? eased * len : (1 - eased) * len;
			const at = el.getPointAtLength(dist);
			heads.current
				.get(p.id)
				?.setAttribute("transform", `translate(${at.x} ${at.y})`);
			rides.current
				.get(p.id)
				?.setAttribute(
					"style",
					`transform:${vertical ? "translate(14px, -50%)" : "translate(-50%, calc(-100% - ${p.forward ? 58 : 86}px))"} translate(${at.x}px, ${at.y}px)`,
				);
			const tail = Math.min(130, len * 0.45);
			const line = tails.current.get(p.id);
			if (line) {
				line.setAttribute(
					"stroke-dashoffset",
					String(p.forward ? tail - dist : -dist),
				);
				line.style.opacity = String(p.ghost ? 0.5 - u * 0.3 : 1 - u * 0.6);
			}
		};
		if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
			for (const p of pulses) place(p, 1);
			return;
		}
		let frame = 0;
		const tick = () => {
			const now = performance.now();
			for (const p of pulses) place(p, Math.min(1, (now - p.at) / TRAVEL_MS));
			frame = requestAnimationFrame(tick);
		};
		frame = requestAnimationFrame(tick);
		return () => cancelAnimationFrame(frame);
	}, [pulses, len, vertical]);

	const label = `${names[last.from]} → ${names[last.to]}`;
	return (
		<>
			<g
				className={`cable ${tone}${selected ? " selected" : ""}`}
				style={{ ["--busy"]: Math.min(1, Math.max(0, (cable.asks + cable.replies + cable.sends - 2) / 28)) } as CSSProperties}
				data-kind={cool?.kind ?? latest}
				data-lit={cool ? "" : undefined}
			>
				<path className="shadow" d={d} />
				<path className="sheath" d={d} />
				<path className="ribs" d={d} />
				<path className="core" d={d} />
				{pulses.map((p) => (
					<path
						key={p.id}
						ref={set(tails.current, p.id)}
						className={`tail ${p.kind}${p.ghost ? " ghost" : ""}`}
						style={{ strokeDasharray: `${Math.min(130, len * 0.45)} ${len || 1}` }}
						d={d}
					/>
				))}
				{pulses.map((p) => (
					<g
						key={p.id}
						ref={set(heads.current, p.id)}
						className={`head ${p.kind}${p.ghost ? " ghost" : ""}`}
						transform={`translate(${p.forward ? a.x : b.x} ${p.forward ? a.y : b.y})`}
					>
						<circle className="halo" r="12" />
						<circle className="pip" r="4.5" />
					</g>
				))}
				<path ref={path} className="hit" d={d}>
					<title>{cableLabel(cable, names)}</title>
				</path>
				{/* The path leaves a away from its housing and arrives at b toward its own, so the plug at b backs off the other way. */}
				<g transform={`translate(${a.x} ${a.y}) rotate(${exits[0]})`}>
					<g transform={out[0] ? "translate(8 0)" : undefined}>{ferrule}</g>
				</g>
				<g transform={`translate(${b.x} ${b.y}) rotate(${exits[1]})`}>
					<g transform={out[1] ? "translate(-8 0)" : undefined}>{ferrule}</g>
				</g>
				{pulses.filter((p) => !p.ghost).map((p) => (
					<circle
						key={p.id}
						className={`dock ${p.kind}`}
						style={{ animationDelay: `${TRAVEL_MS}ms` }}
						cx={p.forward ? b.x : a.x}
						cy={p.forward ? b.y : a.y}
						r="9"
					/>
				))}
				{geo?.wait?.map((spot, end) => {
					const jack = end ? b : a;
					return waiting[end] > 0 ? (
						<g key={end} className="waiting" transform={`translate(${spot.x} ${spot.y})`}>
							<title>
{`${waiting[end]} unanswered ${waiting[end] === 1 ? "ask" : "asks"} at ${names[end ? cable.a : cable.b]}`}
							</title>
							<circle r="8" />
							<circle className="pulse" r="8" />
							<text y="3.5">{waiting[end]}</text>
							{since[end] > 0 && (
								<text
									className="age"
									x={vertical ? 13 : spot.x >= jack.x ? -4 : 4}
									y={vertical ? 4 : -13}
									style={{ textAnchor: vertical || spot.x >= jack.x ? "start" : "end" }}
								>
									{waited(wall - since[end])}
								</text>
							)}
						</g>
					) : null;
				})}
			</g>
			<EdgeLabelRenderer>
				{/* The sleeve: the newest message, strapped to its cable while it is fresh or in focus. */}
				{sleeve && (
					<button
						type="button"
						className={`tag ${latest} ${tone}${sleeve.quiet ? " quiet" : ""}${sleeve.front ? " front" : ""}`}
						style={
							{
							transform: `translate(-50%, -50%) translate(${sleeve.x}px, ${sleeve.y}px)`,
							["--sleeve"]: `${sleeve.w}px`,
						} as CSSProperties}
						onClick={(e) => {
							e.stopPropagation();
							onPick(last.id);
						}}
						tabIndex={-1}
						aria-label={`Latest message from ${label}: ${last.preview ?? ""}`}
						title={`${clock(stamp)} · ${label}`}
					>
						<i className="dot" />
						<span className="tag-text">{last.preview || "No text"}</span>
					</button>
				)}
				{!calm &&
					pulses.filter((p) => !p.ghost).map((p) => (
						<div
						key={p.id}
						ref={set(rides.current, p.id)}
						className={`ride ${p.kind}`}
						style={{
							transform: `translate(-50%, calc(-100% - ${p.forward ? 58 : 86}px)) translate(${p.forward ? a.x : b.x}px, ${p.forward ? a.y : b.y}px)`,
						}}
						aria-hidden="true"
					>
						<i className="dot" />
						{p.preview.length > 46 ? p.preview.slice(0, 45) + "…" : p.preview}
					</div>
				))}
			</EdgeLabelRenderer>
		</>
	);
}
