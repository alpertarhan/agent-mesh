import { useEffect, useId, useRef, type CSSProperties } from "react";

/** How a figure stands: busy at its laptop, idle, waiting for the user, gone, or saying nothing. */
export type Mood = "busy" | "idle" | "waiting" | "offline" | "unknown";
type Head = "round" | "square" | "circle" | "stalks" | "pixel" | "screen" | "heart" | "dome" | "arch";
type Mark = "prompt" | "burst" | "knot" | "pixpi" | "frame" | "bolt" | "x" | "infinity" | "pinwheel" | "arch";

/**
 * What a harness looks like on the shelf, in the colours of its own brand. Every head and every mark is drawn here
 * as a small original figure that recalls the harness; no logo file is shipped.
 */
type Kit = {
	/** the body, and the plank a crew takes from its lead */
	c: string;
	/** feet, arms and antennae */
	deep: string;
	/** the head when it is not the colour of the body */
	cap?: string;
	/** the disc on the chest that the mark sits on */
	belly: string;
	/** the mark on the chest */
	ink: string;
	/** the eyes and the mouth */
	eye: string;
	/** a twinkle in each eye */
	glint: string;
	head: Head;
	mark: Mark;
	/** the three blocks of a pixel pi; "shade" is the figure's own gradient */
	logo?: [string, string, string];
	/** the stops of the figure's gradient, from the foot up */
	shade?: string[];
	/** the head and the body take the gradient */
	shaded?: boolean;
	/** near black: at night it keeps a thin lit edge */
	dark?: boolean;
	/** a pincer instead of a mitt */
	claws?: boolean;
	/** a line around every part, for a figure as pale as the ground */
	edge?: string;
};

const KITS: Record<string, Kit> = {
	// Claude Code: Crunchy orange, a book-cloth ivory chest, the sunburst, and the crab's claws.
	claude: { c: "#d97757", deep: tone("#d97757", -0.2), belly: "#f0eee6", ink: "#d97757", eye: "#1f1e1d", glint: "#ffffff", head: "stalks", mark: "burst", claws: true },
	// Codex: near black, the knot in white on the developer blue of its icon.
	codex: { c: "#17191d", deep: "#30353d", belly: "#0080f7", ink: "#ffffff", eye: "#ffffff", glint: "#17191d", head: "square", mark: "knot", dark: true },
	// pi: its pixel pi, block by block: a coral head on a blue body with yellow limbs.
	pi: { c: "#4d9abf", deep: "#f1be58", cap: "#f09082", belly: "#ffffff", ink: "#4d9abf", eye: "#17314b", glint: "#ffffff", head: "pixel", mark: "pixpi", logo: ["#f09082", "#4d9abf", "#f1be58"] },
	// oh-my-pi: the same pixel pi in a magenta to periwinkle gradient, on a dark plum.
	omp: { c: "#b86be0", deep: "#3a1d48", belly: "#1c1024", ink: "#ffffff", eye: "#ffffff", glint: "#1c1024", head: "pixel", mark: "pixpi", logo: ["shade", "shade", "shade"], shade: ["#8a8cf0", "#c063e2", "#e06be0"], shaded: true },
	// OpenCode: black, a screen for a face in a white bezel, and its framed window on the chest.
	opencode: { c: "#131010", deep: "#2d2929", belly: "#ffffff", ink: "#131010", eye: "#ffffff", glint: "#131010", head: "screen", mark: "frame", dark: true },
	// Crush: a violet body with mint limbs under the pink pixel heart of its mascot, a lightning bolt on the chest.
	crush: { c: "#6b50ff", deep: "#00f8c6", cap: "#ff5afa", belly: "#1d1440", ink: "#00f8c6", eye: "#2a1b33", glint: "#ffffff", head: "heart", mark: "bolt" },
	// Grok Build: black and white, a white X on the chest.
	grok: { c: "#0b0b0b", deep: "#2c3037", belly: "#0b0b0b", ink: "#ffffff", eye: "#ffffff", glint: "#0b0b0b", head: "round", mark: "x", dark: true },
	// Muse Code: Meta blue, the loop of its maker in white on a slate chest.
	muse: { c: "#0866ff", deep: tone("#0866ff", -0.22), belly: "#1c2b33", ink: "#ffffff", eye: "#ffffff", glint: "#0866ff", head: "circle", mark: "infinity" },
	// Droid: black, a helmet for a head, the seven-petal mark of its maker in off-white.
	droid: { c: "#0a0a0a", deep: "#2b2b2b", belly: "#0a0a0a", ink: "#fafafa", eye: "#ffffff", glint: "#0a0a0a", head: "dome", mark: "pinwheel", dark: true },
	// Antigravity: white, under an arch in the four colours of its maker, the same arch on the chest.
	agy: { c: "#ffffff", deep: "#b4c3ec", belly: "#ffffff", ink: "shade", eye: "#17314b", glint: "#ffffff", head: "arch", mark: "arch", shade: ["#3186ff", "#00b95c", "#fbbc04", "#fc413d"], edge: "#c3d0e3" },
};
const OTHER: Kit = { c: "#8593aa", deep: tone("#8593aa", -0.22), belly: "#ffffff", ink: "#8593aa", eye: "#17314b", glint: "#ffffff", head: "round", mark: "prompt" };
export const kitOf = (harness: string): Kit => KITS[harness] ?? OTHER;

/** The same colour a step darker (n below 0) or lighter, for feet, arms and antennae. */
function tone(hex: string, n: number) {
	const v = [1, 3, 5].map((i) => Math.round(parseInt(hex.slice(i, i + 2), 16) * (1 + n)));
	return "#" + v.map((x) => Math.max(0, Math.min(255, x)).toString(16).padStart(2, "0")).join("");
}

const INK = "#17314b",
	PAPER = "#ffffff";

/** The rays of the sunburst: none the same length. */
const BURST = [5.4, 4.3, 5.1, 4, 5.6, 4.5, 5.2, 4.1, 5.5, 4.4, 5, 4.6];
/** The pixel heart, row by row: x, y and width of each block, three pixels tall. */
const HEART: [number, number, number][] = [
	[12, 5, 9],
	[27, 5, 9],
	[9, 8, 30],
	[12, 17, 24],
	[15, 20, 18],
	[18, 23, 12],
	[21, 26, 6],
];

/** The mark on the chest, drawn in a 12 by 12 box. */
function Chest({ kind, ink, logo }: { kind: Mark; ink: string; logo: [string, string, string] }) {
	const solid = { fill: ink, className: "mark" };
	const line = { fill: "none", stroke: ink, strokeWidth: 1.5, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, className: "mark" };
	switch (kind) {
		case "burst":
			return (
				<g {...line} strokeWidth={1.4}>
					{BURST.map((r, i) => {
						const a = ((i * 30 + 7) * Math.PI) / 180;
						return <path key={i} d={"M" + (6 + 1.3 * Math.cos(a)).toFixed(2) + " " + (6 + 1.3 * Math.sin(a)).toFixed(2) + "l" + (r * Math.cos(a)).toFixed(2) + " " + (r * Math.sin(a)).toFixed(2)} />;
					})}
				</g>
			);
		case "knot":
			return (
				<g {...line} strokeWidth={1.1}>
					{[0, 60, 120].map((a) => (
						<ellipse key={a} cx="6" cy="6" rx="4.7" ry="1.5" transform={"rotate(" + a + " 6 6)"} />
					))}
				</g>
			);
		case "pixpi":
			return (
				<g>
					<rect className="mark" x="1.8" y="1.6" width="8.4" height="2.9" fill={logo[0]} />
					<rect className="mark" x="1.8" y="4.5" width="2.9" height="6.1" fill={logo[1]} />
					<rect className="mark" x="7.3" y="7.7" width="2.9" height="2.9" fill={logo[2]} />
				</g>
			);
		case "frame":
			return <path {...solid} fillRule="evenodd" d="M3.2 1.2h5.6a2 2 0 0 1 2 2v5.6a2 2 0 0 1-2 2H3.2a2 2 0 0 1-2-2V3.2a2 2 0 0 1 2-2zm.7 2.4v4.8h4.2V3.6z" />;
		case "bolt":
			return <path {...solid} d="M7 .6 2.6 6.9h3L5.2 11.4 9.9 4.9H6.6z" />;
		case "x":
			return (
				<g {...solid}>
					<path d="M1.4 1h3.1L11 11H7.9z" />
					<path d="M10.6 1H7.5L1 11h3.1z" />
				</g>
			);
		case "infinity":
			return <path {...line} strokeWidth={1.5} d="M6 6C4.9 4 4.1 3.1 3 3.1A2.9 2.9 0 0 0 3 8.9C4.1 8.9 4.9 8 6 6s1.9-2.9 3-2.9a2.9 2.9 0 0 1 0 5.8C7.9 8.9 7.1 8 6 6z" />;
		case "pinwheel":
			return (
				<g {...solid}>
					{[0, 1, 2, 3, 4, 5, 6].map((i) => (
						<path key={i} d="M6 6C5.7 3.5 6.7 1.3 8.5.9 8.8 3.2 7.8 5.4 6 6z" transform={"rotate(" + ((i * 360) / 7).toFixed(2) + " 6 6)"} />
					))}
				</g>
			);
		case "arch":
			return <path className="mark" fill="none" stroke={ink} strokeWidth={2.2} strokeLinecap="round" d="M1.8 10.6V8.6a4.2 4.2 0 0 1 8.4 0v2" />;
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
	/** glad under a stream of mail, or on fire with it */
	expr?: "glad" | "joy";
	/** the side its eyes go to: toward the figure it throws to or catches from, or the busiest on its shelf */
	look?: "l" | "r";
		/** idle in a harness nothing wakes: eyes closed, a small z over its head */
		sleep?: boolean;
	/** mail keeps coming: a halo in its own colour, then paper planes circling its head and notes piling at its feet */
	heat?: "buzzing" | "fire";
};

/** One agent as a small figure in its harness's colours: feet on the shelf, a face that says how it is doing. */
/** True when the system asks for less motion: then nothing circles a figure's head. */
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

export function Buddy({ harness, mood, lead = false, blink, expr, look, heat, sleep = false }: Props) {
	const k = kitOf(harness);
	// A figure makes its own gradient: ids are unique in a page, and a shelf holds many figures.
	const uid = useId().replace(/[^a-zA-Z0-9]/g, "");
	const stops = k.shade ?? [];
	const shade = stops.length ? "url(#s" + uid + ")" : k.c;
	const coat = k.shaded ? shade : k.c;
	const skin = k.shaded ? shade : (k.cap ?? k.c);
	const ink = k.ink === "shade" ? shade : k.ink;
	const logo: [string, string, string] = k.logo ? (k.logo.map((f) => (f === "shade" ? shade : f)) as [string, string, string]) : [ink, ink, ink];
	const here = mood !== "offline";
	const eye = !here ? "var(--ink-3)" : k.eye;
	const deep = k.deep;
	const rim = k.edge ? { stroke: k.edge, strokeWidth: 1 } : {};
	const stroke = { stroke: eye, strokeWidth: 1.3, strokeLinecap: "round" as const, fill: "none" };
	const wire = { stroke: k.dark ? k.ink : deep, strokeWidth: 1.6, strokeLinecap: "round" as const };
	const px = k.head === "pixel";
	// A hand is a mitt, or the pincer of a harness that has claws; the pincer opens away from the arm. It is drawn
	// where its arm ends, and carries from there when the figure throws or catches.
	const hand = (side: "l" | "r", x: number, y: number, up = false) => (
		<g className={"palm " + side} data-x={x} data-y={y}>
			{px ? <rect className="hand" x={x - 2.6} y={y - 2.6} width="5.2" height="5.2" rx=".6" fill={deep} /> : <circle className="hand" cx={x} cy={y} r={k.claws ? 3.4 : 2.7} fill={k.c} />}
			{k.claws && here ? <path d={"M" + x + " " + (up ? y - 3.7 : y + 3.7) + "V" + (up ? y + 0.2 : y - 0.2)} stroke="var(--ground)" strokeWidth="1.6" strokeLinecap="round" /> : null}
		</g>
	);
	const armDown = (side: "l" | "r", x: number) => <rect className={"arm " + side} x={x} y="27.5" width="5.5" height="11" rx={px ? 0.8 : 2.75} fill={deep} {...rim} />;
	const hands = !here
		? null
		: mood === "busy"
			? (
				<>
					{hand("l", 19.4, 36)}
					{hand("r", 28.6, 36)}
				</>
			)
			: mood === "waiting"
				? (
					<>
						{hand("l", 9.25, 39.5)}
						{hand("r", 36.6, 14.2, true)}
					</>
				)
				: (
					<>
						{hand("l", 9.25, 39.5)}
						{hand("r", 38.75, 39.5)}
					</>
				);
	const head =
		k.head === "square" ? (
			<rect className="head" x="9" y="5" width="30" height="23" rx="5" fill={skin} {...rim} />
		) : k.head === "circle" ? (
			<circle className="head" cx="24" cy="16.5" r="13.5" fill={skin} {...rim} />
		) : k.head === "pixel" ? (
			<path className="head" d="M12 5h24v3h3v17h-3v3H12v-3H9V8h3z" fill={skin} />
		) : k.head === "screen" ? (
			<>
				<rect className="head" x="8" y="5" width="32" height="23" rx="4.5" fill={PAPER} />
				<rect className="body" x="11" y="8" width="26" height="17" rx="2.2" fill={k.c} />
				<rect className="mark" x="13" y="9.6" width="8" height="2.6" rx="1.3" fill="#5a5858" />
			</>
		) : k.head === "heart" ? (
			<>
				{HEART.map(([x, y, w]) => (
					<rect key={x + "-" + y} className="head" x={x} y={y} width={w} height={y === 8 ? 9 : 3} fill={skin} />
				))}
			</>
		) : k.head === "dome" ? (
			<path className="head" d="M9.5 28.5V17a14.5 14.5 0 0 1 29 0v11.5z" fill={skin} />
		) : k.head === "arch" ? (
			<>
				{/* The arch stands behind the head, as a halo does. */}
				<path className="mark" d="M11.5 19V12a12.5 12.5 0 0 1 25 0v7" fill="none" stroke={shade} strokeWidth="3.4" strokeLinecap="round" />
				<circle className="head" cx="24" cy="18" r="12.5" fill={skin} {...rim} />
			</>
		) : (
			<rect className="head" x="9" y="5" width="30" height="23" rx="9" fill={skin} {...rim} />
		);
	const crown =
		k.head === "stalks"
			? (
				<>
					<circle className="head" cx="16.5" cy="5.4" r="2.7" fill={skin} />
					<circle className="head" cx="31.5" cy="5.4" r="2.7" fill={skin} />
				</>
			)
			: k.head === "dome"
				? (
				<>
					<line x1="17.5" y1="5" x2="15" y2="1.6" {...wire} />
					<line x1="30.5" y1="5" x2="33" y2="1.6" {...wire} />
					<circle className="head" cx="14.6" cy="1.5" r="1.7" fill={k.ink} />
					<circle className="head" cx="33.4" cy="1.5" r="1.7" fill={k.ink} />
				</>
			)
				: null;
	const eyeX = [19, 29],
		eyeY = 16.3,
		wide = mood === "waiting" ? 2.7 : 2.5,
		tall = mood === "waiting" ? 3.7 : mood === "busy" ? 2.1 : 3.1;
	// Glad and on fire get an open smile that shows the tongue. A figure that waits for the user keeps its own face.
	const glad = !!expr && here && mood !== "waiting",
		joy = expr === "joy",
		my = k.head === "heart" ? 20.6 : 21.8,
		smile = joy ? "M18.8 " + (my - 0.8) + "q5.2 6.4 10.4 0z" : "M19.6 " + (my - 0.6) + "q4.4 4.8 8.8 0z",
		tongue = joy ? "M21.6 " + (my + 0.9) + "q2.4 1.9 4.8 0z" : "M22 " + (my + 0.3) + "q2 1.5 4 0z",
		ey = k.head === "heart" ? 14.4 : 16.9;
	const mouth =
		!here
			? k.head === "heart"
				? "M22.6 20.8h2.8"
				: "M22 22.4h4"
			: k.head === "heart"
				? mood === "idle"
					? "M21.4 20.4q2.6 1.7 5.2 0"
					: mood === "busy"
						? "M21 20.6q1.5-1.3 3 0t3 0"
						: "M22.4 20.6h3.2"
				: mood === "idle"
					? "M20.6 21.6q3.4 2.7 6.8 0"
					: mood === "busy"
						? "M20.8 22.3q1.6-1.5 3.2 0t3.2 0"
						: "M21.6 22.2h4.8";
	const face = (
		<>
			{/* The gaze turns as a whole, under the eyes that blink on their own. */}
			<g className="gaze">
				<g className="eyes">
					{!here || sleep ? (
						<>
							<path {...stroke} d="M16.6 16.4q2.4 2.3 4.8 0" />
							<path {...stroke} d="M26.6 16.4q2.4 2.3 4.8 0" />
						</>
					) : joy ? (
						<>
							<path {...stroke} d={"M16.4 " + ey + "q2.6-2.7 5.2 0"} />
							<path {...stroke} d={"M26.4 " + ey + "q2.6-2.7 5.2 0"} />
						</>
					) : k.head === "heart" ? (
						<>
							<rect x="18.1" y="12.2" width="1.8" height="4.2" fill={eye} />
							<rect x="28.1" y="12.2" width="1.8" height="4.2" fill={eye} />
						</>
					) : px ? (
						<>
							{eyeX.map((x) => (
								<g key={x}>
									<rect x={x - 1.7} y={eyeY - tall} width="3.4" height={tall * 2} fill={eye} />
									<rect x={x + 0.2} y={eyeY - tall + 0.5} width="1.1" height="1.1" fill={k.glint} />
								</g>
							))}
						</>
					) : (
						<>
							{eyeX.map((x) => (
								<g key={x}>
									<ellipse cx={x} cy={eyeY} rx={wide} ry={tall} fill={eye} />
									<circle cx={x + 0.9} cy={eyeY - 1} r="0.85" fill={k.glint} />
								</g>
							))}
						</>
					)}
				</g>
			</g>
			{sleep ? <text className="zzz" x="35" y="7.5" fontSize="8" fontWeight="700" fill="var(--ink-2)">z</text> : null}
						{!glad && here && mood === "busy" ? (
				<>
					<path {...stroke} d="M16.3 11.4l4.6 1.1" />
					<path {...stroke} d="M31.7 11.4l-4.6 1.1" />
				</>
			) : !glad && here && mood === "waiting" ? (
				<>
					<path {...stroke} d="M16.6 10.6q2.3-2 4.6-.5" />
					<path {...stroke} d="M31.4 10.6q-2.3-2-4.6-.5" />
				</>
			) : null}
			{k.head === "heart" && here ? (
				<>
					<rect className="mark" x="13.4" y="16.2" width="3" height="1.6" fill="#e24bcf" />
					<rect className="mark" x="31.6" y="16.2" width="3" height="1.6" fill="#e24bcf" />
				</>
			) : null}
			{here && mood === "waiting" ? (
				<ellipse cx="24" cy="22.2" rx={k.head === "heart" ? 1.8 : 2.1} ry={k.head === "heart" ? 2 : 2.6} fill={eye} />
			) : glad ? (
				<>
					<path d={smile} fill={eye} />
					<path d={tongue} fill="#ff9d9d" />
				</>
			) : (
				<path {...stroke} d={mouth} />
			)}
			{glad ? (
				<>
					<ellipse className="blush" cx="15.2" cy={my - 1.1} rx="2.7" ry="1.5" />
					<ellipse className="blush" cx="32.8" cy={my - 1.1} rx="2.7" ry="1.5" />
				</>
			) : null}
		</>
	);
	const el = useRef<SVGSVGElement>(null);
	// Paper planes circle the head of a figure that mail keeps coming to, behind the head and out at its sides.
	useEffect(() => {
		const svg = el.current;
		if (!heat || !svg) return;
		const orbit = svg.querySelector(".orbit");
		if (!orbit) return;
		const ms = heat === "fire" ? 2400 : 3600;
		if (calm()) return;
		// An ellipse round the top of the head: each plane turns with its path, and is smaller where it passes out of sight.
		const turns = Array.from({ length: 25 }, (_, n) => {
			const u = (n / 24) * Math.PI * 2,
				x = 19 * Math.cos(u),
				y = 6.5 * Math.sin(u),
				facing = (Math.atan2(6.5 * Math.cos(u), -19 * Math.sin(u)) * 180) / Math.PI;
			return { transform: "translate(" + (24 + x).toFixed(1) + "px, " + (9 + y).toFixed(1) + "px) rotate(" + facing.toFixed(0) + "deg) scale(" + (y > 0 ? 0.75 : 1) + ")" };
		});
		const runs = [...orbit.children].map((p, i) => p.animate(turns, { duration: ms, iterations: Infinity, delay: (-i * ms) / 3 }));
		return () => runs.forEach((r) => r.cancel());
	}, [heat]);
	return (
		<svg
			className="buddy"
			viewBox="0 0 48 50"
			width={lead ? 54 : 48}
			height={lead ? 56 : 50}
			ref={el}
			data-mood={mood}
			data-dark={k.dark || undefined}
			data-expr={glad ? expr : undefined}
			data-look={look}
			data-heat={heat}
			aria-hidden="true"
			style={{ "--blink": blink + "s" } as CSSProperties}
		>
			{heat ? (
				<defs>
					<radialGradient id={"h" + uid}>
						<stop offset="0" stopColor={k.c} stopOpacity=".5" />
						<stop offset="0.7" stopColor={k.c} stopOpacity=".18" />
						<stop offset="1" stopColor={k.c} stopOpacity="0" />
					</radialGradient>
				</defs>
			) : null}
			{stops.length > 0 ? (
				<defs>
					<linearGradient id={"s" + uid} x1="0" y1="1" x2="0" y2="0">
						{stops.map((stop, i) => (
							<stop key={stop + i} offset={stops.length > 1 ? i / (stops.length - 1) : 0} stopColor={stop} />
						))}
					</linearGradient>
				</defs>
			) : null}
			{heat ? <circle className="halo" cx="24" cy="24" r="36" fill={"url(#h" + uid + ")"} /> : null}
			<ellipse className="cast" cx="24" cy="48" rx={lead ? 17 : 14.5} ry="2.2" />
			<g className="torso">
				<rect className="foot" x="15" y="42.5" width="7" height="5.5" rx={px ? 0.6 : 2.6} fill={deep} {...rim} />
				<rect className="foot" x="26" y="42.5" width="7" height="5.5" rx={px ? 0.6 : 2.6} fill={deep} {...rim} />
				{mood === "busy" && here ? (
					<>
						<rect className="arm l" x="8.2" y="28.5" width="5.5" height="10" rx={px ? 0.8 : 2.75} fill={deep} transform="rotate(-30 10.95 28.5)" {...rim} />
						<rect className="arm r" x="34.3" y="28.5" width="5.5" height="10" rx={px ? 0.8 : 2.75} fill={deep} transform="rotate(30 37.05 28.5)" {...rim} />
					</>
				) : (
					<>
						{armDown("l", 6.5)}
						{mood === "waiting" && here ? <rect className="arm r" x="37.4" y="15.5" width="5.5" height="12.5" rx={px ? 0.8 : 2.75} fill={deep} transform="rotate(-24 40.15 27.5)" {...rim} /> : armDown("r", 36)}
					</>
				)}
				{px ? (
					<path className="body" d="M14 23h20v3h3v15h-3v3H14v-3h-3V26h3z" fill={coat} />
				) : (
					<rect className="body" x="11" y="23" width="26" height="21" rx="9.5" fill={coat} {...rim} />
				)}
				<circle className="chest" cx="24" cy="33" r="5.6" fill={k.belly} />
				<g transform="translate(18 27)">
					<Chest kind={k.mark} ink={here ? ink : "none"} logo={logo} />
				</g>
				{mood === "busy" && here ? (
					<>
						<path d="M17.6 42.4L19 35.6h10l1.4 6.8z" fill="#e9eff8" stroke={INK} strokeWidth="1" />
						<rect x="14.2" y="42" width="19.6" height="2.4" rx="1.2" fill={INK} />
					</>
				) : null}
				{hands}
				{/* Notes pile at the feet of a figure that mail keeps coming to. */}
				{heat === "fire" ? (
					<g className="pile" fill="#fff" stroke={INK} strokeWidth=".6">
						<rect x="3.6" y="43.6" width="8" height="5" rx=".6" transform="rotate(-14 7.6 46.1)" />
						<rect x="35.8" y="44.4" width="8" height="5" rx=".6" transform="rotate(11 39.8 46.9)" />
						<rect x="8.6" y="46.6" width="7" height="4.4" rx=".6" transform="rotate(5 12.1 48.8)" />
					</g>
				) : null}
				{lead ? (
					<>
						<line x1="7.6" y1="39" x2="7.6" y2="8" stroke={k.dark ? PAPER : INK} strokeWidth="1.4" strokeLinecap="round" />
						<path className="flag" d="M8.3 8.2L21.5 11.2 8.3 14.2z" />
					</>
				) : null}
			</g>
			{heat && !calm() ? (
				<g className="orbit" fill="#fff" stroke={INK} strokeWidth=".7" strokeLinejoin="round">
					{[0, 1, 2].map((i) => (
						<path key={i} d="M-3.2 0 3.2-2 1 2z" />
					))}
				</g>
			) : null}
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
