import type { CSSProperties } from "react";

/** How a figure stands: busy at its laptop, idle, waiting for the user, gone, or saying nothing. */
export type Mood = "busy" | "idle" | "waiting" | "offline" | "unknown";
type Head = "round" | "square" | "circle" | "hex" | "wide" | "notch" | "visor" | "star" | "antenna" | "twin" | "stalks";
type Mark = "crab" | "knot" | "spark" | "pi" | "pidots" | "frame" | "heart" | "ring" | "m" | "pinwheel" | "prompt";
/** What a harness looks like on the shelf. The colour names the harness; every head and every mark is drawn here. */
export type Kit = { c: string; face: "ink" | "paper"; head: Head; claws?: boolean; mark: Mark };
const KITS: Record<string, Kit> = {
	claude: { c: "#d97757", face: "ink", head: "stalks", claws: true, mark: "crab" },
	codex: { c: "#17191d", face: "paper", head: "square", mark: "knot" },
	agy: { c: "#6b8ff2", face: "ink", head: "antenna", mark: "spark" },
	pi: { c: "#2aa8a0", face: "ink", head: "circle", mark: "pi" },
	omp: { c: "#5b6ee1", face: "ink", head: "hex", mark: "pidots" },
	opencode: { c: "#8fbf4d", face: "ink", head: "wide", mark: "frame" },
	crush: { c: "#e0567f", face: "ink", head: "notch", mark: "heart" },
	grok: { c: "#23262b", face: "paper", head: "visor", mark: "ring" },
	muse: { c: "#9a6bb5", face: "ink", head: "star", mark: "m" },
	droid: { c: "#6e8aa8", face: "ink", head: "twin", mark: "pinwheel" },
};
const OTHER: Kit = { c: "#8593aa", face: "ink", head: "round", mark: "prompt" };
export const kitOf = (harness: string): Kit => KITS[harness] ?? OTHER;

/** The same colour a step darker (n below 0) or lighter, for feet, arms and antennae. */
function tone(hex: string, n: number) {
	const v = [1, 3, 5].map((i) => Math.round(parseInt(hex.slice(i, i + 2), 16) * (1 + n)));
	return "#" + v.map((x) => Math.max(0, Math.min(255, x)).toString(16).padStart(2, "0")).join("");
}

const INK = "#17314b",
	PAPER = "#ffffff";

/** The mark on the chest, drawn in a 12 by 12 box. */
function Chest({ kind, colour }: { kind: Mark; colour: string }) {
	const solid = { fill: colour, className: "mark" };
	const line = { fill: "none", stroke: colour, strokeWidth: 1.6, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, className: "mark" };
	switch (kind) {
		case "crab":
			return (
				<g {...solid}>
					<path d="M3.1 2.9A1.9 1.9 0 1 1 1 1.2zM8.9 2.9A1.9 1.9 0 1 0 11 1.2z" />
					<ellipse cx="6" cy="7.2" rx="5" ry="3.7" />
					<circle cx="4.3" cy="6.6" r=".9" fill={PAPER} />
					<circle cx="7.7" cy="6.6" r=".9" fill={PAPER} />
				</g>
			);
		case "knot":
			return (
				<g {...solid}>
					{[0, 60, 120].map((a) => (
						<ellipse key={a} cx="6" cy="6" rx="5.3" ry="2" transform={"rotate(" + a + " 6 6)"} />
					))}
				</g>
			);
		case "spark":
			return <path {...solid} d="M6 .5l1.5 4L11.5 6 7.5 7.5 6 11.5 4.5 7.5.5 6l4-1.5z" />;
		case "pi":
			return <path {...solid} d="M1.2 2.6h9.6v1.7H8.5v6.6H6.8V4.3H5.2v6.6H3.5V4.3H1.2z" />;
		case "pidots":
			return (
				<g {...solid}>
					<path d="M1.4 2.4h9.2v1.6H7.2v5.2H5.6V4H3.4v7.4H1.8V4h-.4z" />
					<circle cx="7" cy="8.6" r=".9" />
					<circle cx="9.2" cy="10" r="1.3" />
				</g>
			);
		case "frame":
			return <path {...solid} fillRule="evenodd" d="M1.6 1.6h6.8v2.6h2v6.6H1.6zM3.9 3.9v4.6h4.2V3.9z" />;
		case "heart":
			return <path {...solid} d="M6 11C2.6 8.2 1.5 6.5 1.5 5.1 1.5 3.8 2.5 3 3.7 3 4.6 3 5.4 3.6 6 4.4 6.6 3.6 7.4 3 8.3 3 9.5 3 10.5 3.8 10.5 5.1 10.5 6.5 9.4 8.2 6 11z" />;
		case "ring":
			return (
				<g {...line}>
					<path d="M10.9 5.9A4.6 4.6 0 1 1 6.1 1.4" />
					<path d="M6 6l5.2-5.2" />
				</g>
			);
		case "m":
			return (
				<g {...line}>
					<path d="M1.8 10.4L3.4 2.8 5.9 7.6 8.4 2.8 9.7 10.4" />
					<path d="M10.2 1l.5 1.3 1.3.5-1.3.5-.5 1.3-.5-1.3-1.3-.5 1.3-.5z" fill={colour} stroke="none" />
				</g>
			);
		case "pinwheel":
			return (
				<g {...solid}>
					{[0, 90, 180, 270].map((a) => (
						<path key={a} d="M6 6V1.5C4 1.3 2.3 2.2 1.5 4Q3.9 4 6 6z" transform={"rotate(" + a + " 6 6)"} />
					))}
				</g>
			);
		default:
			return (
				<g {...solid}>
					<rect x="1.8" y="1.8" width="8.4" height="8.4" rx="2.4" />
					<rect x="4.2" y="4.2" width="3.6" height="3.6" rx="1" fill={PAPER} />
				</g>
			);
	}
}

type Props = {
	harness: string;
	mood: Mood;
	/** a lead stands a little larger, with a pennant */
	lead?: boolean;
	/** seconds before this figure blinks, spread out so a shelf never blinks at once */
	blink: number;
};

/** One agent as a small figure: feet on the shelf, a face that says how it is doing, the harness on its chest. */
export function Buddy({ harness, mood, lead = false, blink }: Props) {
	const k = kitOf(harness);
	const paper = k.face === "paper";
	const here = mood !== "offline";
	const eye = !here ? "var(--ink-3)" : paper ? PAPER : INK;
	const glint = paper ? k.c : PAPER;
	const deep = tone(k.c, -0.22);
	const stroke = { stroke: eye, strokeWidth: 1.3, strokeLinecap: "round" as const, fill: "none" };
	const wire = { stroke: deep, strokeWidth: 1.6, strokeLinecap: "round" as const };
	// A hand is a mitt, or the pincer of a harness that has claws; the pincer opens away from the arm.
	const hand = (x: number, y: number, up = false) => (
		<g>
			<circle className="hand" cx={x} cy={y} r={k.claws ? 3.4 : 2.7} fill={k.c} />
			{k.claws && here ? <path d={"M" + x + " " + (up ? y - 3.7 : y + 3.7) + "V" + (up ? y + 0.2 : y - 0.2)} stroke="var(--ground)" strokeWidth="1.6" strokeLinecap="round" /> : null}
		</g>
	);
	const armDown = (x: number) => <rect className="arm" x={x} y="27.5" width="5.5" height="11" rx="2.75" fill={deep} />;
	const hands = !here
		? null
		: mood === "busy"
			? (
					<>
						{hand(19.4, 36)}
						{hand(28.6, 36)}
					</>
				)
			: mood === "waiting"
				? (
						<>
							{hand(9.25, 39.5)}
							{hand(36.6, 14.2, true)}
						</>
					)
				: (
						<>
							{hand(9.25, 39.5)}
							{hand(38.75, 39.5)}
						</>
					);
	const head =
		k.head === "square" ? (
			<rect className="head" x="9" y="5" width="30" height="23" rx="5" fill={k.c} />
		) : k.head === "circle" ? (
			<circle className="head" cx="24" cy="16.5" r="13.5" fill={k.c} />
		) : k.head === "hex" ? (
			<polygon className="head" points="9,16.5 16.5,4.5 31.5,4.5 39,16.5 31.5,28.5 16.5,28.5" fill={k.c} />
		) : k.head === "wide" ? (
			<rect className="head" x="6" y="7" width="36" height="21" rx="10.5" fill={k.c} />
		) : k.head === "notch" ? (
			<path className="head" d="M9 14a9 9 0 0 1 9-9h2.2a3.8 3.8 0 0 0 7.6 0H30a9 9 0 0 1 9 9v4.5a9 9 0 0 1-9 9H18a9 9 0 0 1-9-9z" fill={k.c} />
		) : (
			<rect className="head" x="9" y="5" width="30" height="23" rx="9" fill={k.c} />
		);
	const crown =
		k.head === "stalks"
			? (
					<>
						<circle className="head" cx="16.5" cy="5.4" r="2.7" fill={k.c} />
						<circle className="head" cx="31.5" cy="5.4" r="2.7" fill={k.c} />
					</>
				)
			: k.head === "antenna"
				? (
						<>
							<line x1="24" y1="6" x2="24" y2="1.8" {...wire} />
							<circle className="head" cx="24" cy="2" r="1.9" fill={deep} />
						</>
					)
				: k.head === "twin"
					? (
							<>
								<line x1="17" y1="6" x2="14.8" y2="2" {...wire} />
								<line x1="31" y1="6" x2="33.2" y2="2" {...wire} />
								<circle className="head" cx="14.5" cy="2.1" r="1.8" fill={deep} />
								<circle className="head" cx="33.5" cy="2.1" r="1.8" fill={deep} />
							</>
						)
					: k.head === "star"
						? <path className="head" d="M24 .4l1.5 3.2 3.2 1.5-3.2 1.5L24 9.8l-1.5-3.2-3.2-1.5 3.2-1.5z" fill={here ? PAPER : "none"} />
						: null;
	const eyeX = [19, 29],
		eyeY = 16.3,
		wide = mood === "waiting" ? 2.7 : 2.5,
		tall = mood === "waiting" ? 3.7 : mood === "busy" ? 2.1 : 3.1;
	const mouth = !here ? "M22 22.4h4" : mood === "idle" ? "M20.6 21.6q3.4 2.7 6.8 0" : mood === "busy" ? "M20.8 22.3q1.6-1.5 3.2 0t3.2 0" : "M21.6 22.2h4.8";
	const face =
		k.head === "visor" ? (
			<>
				<rect className="chest" x="12" y="12" width="24" height="8" rx="4" fill={PAPER} />
				{here ? <path d="M15.6 18l7-6" stroke={k.c} strokeWidth="1.8" strokeLinecap="round" /> : null}
			</>
		) : (
			<>
				<g className="eyes">
					{here ? (
						<>
							{eyeX.map((x) => (
								<g key={x}>
									<ellipse cx={x} cy={eyeY} rx={wide} ry={tall} fill={eye} />
									<circle cx={x + 0.9} cy={eyeY - 1} r="0.85" fill={glint} />
								</g>
							))}
						</>
					) : (
						<>
							<path {...stroke} d="M16.6 16.4q2.4 2.3 4.8 0" />
							<path {...stroke} d="M26.6 16.4q2.4 2.3 4.8 0" />
						</>
					)}
				</g>
				{mood === "busy" ? (
					<>
						<path {...stroke} d="M16.3 11.4l4.6 1.1" />
						<path {...stroke} d="M31.7 11.4l-4.6 1.1" />
					</>
				) : mood === "waiting" ? (
					<>
						<path {...stroke} d="M16.6 10.6q2.3-2 4.6-.5" />
						<path {...stroke} d="M31.4 10.6q-2.3-2-4.6-.5" />
					</>
				) : null}
				{mood === "waiting" && here ? <ellipse cx="24" cy="22.7" rx="2.1" ry="2.6" fill={eye} /> : <path {...stroke} d={mouth} />}
			</>
		);
	return (
		<svg
			className="buddy"
			viewBox="0 0 48 50"
			width={lead ? 54 : 48}
			height={lead ? 56 : 50}
			data-mood={mood}
			data-dark={paper || undefined}
			aria-hidden="true"
			style={{ "--blink": blink + "s" } as CSSProperties}
		>
			<ellipse className="cast" cx="24" cy="48" rx={lead ? 17 : 14.5} ry="2.2" />
			<g className="torso">
				<rect className="foot" x="15" y="42.5" width="7" height="5.5" rx="2.6" fill={deep} />
				<rect className="foot" x="26" y="42.5" width="7" height="5.5" rx="2.6" fill={deep} />
				{mood === "busy" && here ? (
					<>
						<rect className="arm" x="8.2" y="28.5" width="5.5" height="10" rx="2.75" fill={deep} transform="rotate(-30 10.95 28.5)" />
						<rect className="arm" x="34.3" y="28.5" width="5.5" height="10" rx="2.75" fill={deep} transform="rotate(30 37.05 28.5)" />
					</>
				) : (
					<>
						{armDown(6.5)}
						{mood === "waiting" && here ? <rect className="arm" x="37.4" y="15.5" width="5.5" height="12.5" rx="2.75" fill={deep} transform="rotate(-24 40.15 27.5)" /> : armDown(36)}
					</>
				)}
				<rect className="body" x="11" y="23" width="26" height="21" rx="9.5" fill={k.c} />
				<circle className="chest" cx="24" cy="33" r="5.6" fill={PAPER} />
				<g transform="translate(18 27)">
					<Chest kind={k.mark} colour={here ? k.c : "none"} />
				</g>
				{mood === "busy" && here ? (
					<>
						<path d="M17.6 42.4L19 35.6h10l1.4 6.8z" fill="#e9eff8" stroke={INK} strokeWidth="1" />
						<rect x="14.2" y="42" width="19.6" height="2.4" rx="1.2" fill={INK} />
					</>
				) : null}
				{hands}
				{lead ? (
					<>
						<line x1="7.6" y1="39" x2="7.6" y2="8" stroke={INK} strokeWidth="1.4" strokeLinecap="round" />
						<path className="flag" d="M8.3 8.2L21.5 11.2 8.3 14.2z" />
					</>
				) : null}
			</g>
			{head}
			{crown}
			{face}
			{mood === "busy" && here ? (
				<g className="dots" fill={eye}>
					<circle cx="33.5" cy="4.6" r="1.7" />
					<circle cx="38.2" cy="3" r="1.7" />
					<circle cx="42.9" cy="4.6" r="1.7" />
				</g>
			) : null}
			{!here ? (
				<g stroke="var(--ink-3)" fill="none" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round">
					<path d="M35 5.5h4.2L35 9.6h4.2" />
					<path d="M41 1.2h2.8L41 4h2.8" />
				</g>
			) : null}
		</svg>
	);
}
