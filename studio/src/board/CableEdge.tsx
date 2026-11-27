import { EdgeLabelRenderer, type EdgeProps } from "@xyflow/react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Pt } from "../layout";
import { clock, kind } from "../model";
import { TRAVEL_MS } from "../useStudio";
import type { CableData, CableType } from "./MeshBoard";
import type { Pulse } from "./usePulses";

/** A cable leaves each jack straight, then bows to reach the other housing. */
export function bezier(a: Pt, b: Pt, vertical: boolean, down: boolean) {
	const span = vertical ? Math.abs(b.y - a.y) : Math.abs(b.x - a.x);
	const k = Math.min(280, Math.max(110, span * 0.5));
	const s = (vertical ? down : b.x >= a.x) ? 1 : -1;
	return vertical
		? `M${a.x} ${a.y}C${a.x} ${a.y + s * k} ${b.x} ${b.y - s * k} ${b.x} ${b.y}`
		: `M${a.x} ${a.y}C${a.x + s * k} ${a.y} ${b.x - s * k} ${b.y} ${b.x} ${b.y}`;
}
const ferrule = (
	<>
		<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
		<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
	</>
);
const origin = { x: 0, y: 0 };
const EMPTY: CableData = {
	a: origin,
	b: origin,
	vertical: false,
	down: false,
	side: 1,
	cable: { key: "", a: "", b: "", asks: 0, replies: 0, sends: 0, recent: [{ id: "", from: "", to: "", at: 0 }] },
	tone: "",
	pulses: [],
	names: {},
	onPick: () => {},
};

export function CableEdge({ data, selected }: EdgeProps<CableType>) {
	const { a, b, cable, pulses, names, tone, onPick, vertical, down, side } = data ?? EMPTY;
	const d = bezier(a, b, vertical, down);
	const last = cable.recent[0]!;
	const stamp = typeof last.at === "string" ? last.at : "";
	const latest = kind(last);
	// A cable that carried a message in the last minute stays energised.
	const live = !!stamp && Date.now() - Date.parse(stamp) < 60000;
	const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
	const path = useRef<SVGPathElement>(null);
	const [len, setLen] = useState(0);
	const heads = useRef(new Map<string, SVGGElement>());
	const rides = useRef(new Map<string, HTMLDivElement>());
	const tails = useRef(new Map<string, SVGPathElement>());
	const set =
		<T,>(map: Map<string, T>, key: string) =>
		(el: T | null) => {
			if (el) map.set(key, el);
			else map.delete(key);
		};
	useLayoutEffect(() => {
		try {
			setLen(path.current?.getTotalLength() ?? 0);
		} catch {
			setLen(0);
		}
	}, [d]);

	// THE PULSE: one frame loop per cable, only while packets travel on it.
	useEffect(() => {
		if (!pulses.length || !len) return;
		const place = (p: Pulse, t: number) => {
			const el = path.current;
			if (!el) return;
			const eased = t * t * (3 - 2 * t);
			const dist = p.forward ? eased * len : (1 - eased) * len;
			const at = el.getPointAtLength(dist);
			heads.current
				.get(p.id)
				?.setAttribute("transform", `translate(${at.x} ${at.y})`);
			rides.current
				.get(p.id)
				?.setAttribute(
					"style",
					`transform:${vertical ? "translate(14px, -50%)" : "translate(-50%, calc(-100% - 14px))"} translate(${at.x}px, ${at.y}px)`,
				);
			const tail = Math.min(130, len * 0.45);
			const line = tails.current.get(p.id);
			if (line) {
				line.setAttribute(
					"stroke-dashoffset",
					String(p.forward ? tail - dist : -dist),
				);
				line.style.opacity = String(1 - t * 0.6);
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

	const start = vertical ? (down ? 90 : -90) : 0;
	const end = vertical ? (down ? -90 : 90) : 180;
	return (
		<>
			<g
				className={`cable ${tone}${selected ? " selected" : ""}`}
				data-kind={latest}
				data-live={live || undefined}
			>
				<path className="shadow" d={d} />
				<path className="sheath" d={d} />
				<path className="ribs" d={d} />
				<path className="core" d={d} />
				{pulses.map((p) => (
					<path
						key={p.id}
						ref={set(tails.current, p.id)}
						className={`tail ${p.kind}`}
						style={{ strokeDasharray: `${Math.min(130, len * 0.45)} ${len || 1}` }}
						d={d}
					/>
				))}
				{pulses.map((p) => (
					<g
						key={p.id}
						ref={set(heads.current, p.id)}
						className={`head ${p.kind}`}
						transform={`translate(${p.forward ? a.x : b.x} ${p.forward ? a.y : b.y})`}
					>
						<circle className="halo" r="12" />
						<circle className="pip" r="4.5" />
					</g>
				))}
				<path ref={path} className="hit" d={d} />
				<g transform={`translate(${a.x} ${a.y}) rotate(${start})`}>{ferrule}</g>
				<g transform={`translate(${b.x} ${b.y}) rotate(${end})`}>{ferrule}</g>
				{pulses.map((p) => (
					<circle
						key={p.id}
						className={`dock ${p.kind}`}
						style={{ animationDelay: `${TRAVEL_MS}ms` }}
						cx={p.forward ? b.x : a.x}
						cy={p.forward ? b.y : a.y}
						r="9"
					/>
				))}
			</g>
			<EdgeLabelRenderer>
				{/* The cable's label, strapped to its middle like a printed sleeve. */}
				<button
					type="button"
					className={`tag ${latest} ${tone}`}
					style={{
						// Across its cable, never wider than the cable's own span.
						transform: vertical
							? `translate(${side > 0 ? "14px" : "calc(-100% - 14px)"}, -50%) translate(${mid.x}px, ${mid.y}px)`
							: `translate(-50%, -50%) translate(${mid.x}px, ${mid.y}px)`,
						maxWidth: vertical
								? 330
								: Math.min(330, Math.max(168, Math.abs(b.x - a.x) - 16)),
					}}
					onClick={(e) => {
						e.stopPropagation();
						onPick(last.id);
					}}
					aria-label={`Latest message from ${names[last.from]} to ${names[last.to]}: ${last.preview ?? ""}`}
					title={`${clock(stamp)} · ${names[last.from]} → ${names[last.to]}`}
				>
					<i className="dot" />
					<span className="tag-text">{last.preview || "No text"}</span>
				</button>
				{pulses.map((p) => (
					<div
						key={p.id}
						ref={set(rides.current, p.id)}
						className={`ride ${p.kind}`}
						style={{
							transform: `translate(-50%, calc(-100% - 14px)) translate(${p.forward ? a.x : b.x}px, ${p.forward ? a.y : b.y}px)`,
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
