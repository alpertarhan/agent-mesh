import { useEffect, useLayoutEffect, useRef, type CSSProperties } from "react";
import { toMs, waited } from "../layout";
import { harnessOf, isQuiet, levelOf, secondLine, stateOf, type Heat, type Session } from "../model";
import { Buddy, kitOf, type Mood } from "./Buddy";

const MOODS: Mood[] = ["busy", "idle", "waiting", "offline", "unknown"];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

/** What a figure does with its hands for a note in the air: throw it toward a figure on one side, reach for one, or catch it and bring it down. */
export type Act = { kind: "throw" | "reach" | "catch"; key: string; side: 1 | -1 };

type Props = {
	s: Session;
	/** the lead this figure reports to, by name */
	under?: string;
	/** a crew's lead: a little larger, with a pennant */
	lead?: boolean;
	dim: boolean;
	selected: boolean;
	pointed: boolean;
	/** the one figure Tab lands on; the others are reached with the arrow keys */
	tabStop: boolean;
	/** when a note last landed at this figure, in ms: it hops */
	hit?: number;
	act?: Act;
	/** how much mail reached it in the last twenty seconds */
	mail?: number;
	heat?: Heat | null;
	/** it joined the mesh while the board was open: it drops onto the shelf */
	born?: boolean;
	/** the side its eyes go to while its hands are still */
	look?: "l" | "r";
	onFocus: (id: string) => void;
	onSelect: (id: string) => void;
	/** the pointer came to the figure, or left it */
	onPeek: (id: string | null) => void;
};

/** One agent on the shelf: a figure that shows how it is doing, and its nameplate on the shelf front. */
export function Figure({ s, under, lead, dim, selected, pointed, tabStop, hit = 0, act, mail = 0, heat: hot, born, look, onFocus, onSelect, onPeek }: Props) {
	const stand = useRef<HTMLSpanElement>(null);
	const playing = useRef<Animation[]>([]);
	const gesture = useRef("");
	const name = s.name || s.id;
	const level = levelOf(s);
	// Only a figure that hears from its agent shows the state it reported; one that is merely reachable shows none.
	const state = level === "observed" ? stateOf(s) : level === "linked" ? "unknown" : "offline";
	const mood = (MOODS.includes(state as Mood) ? state : "unknown") as Mood;
	// A figure that is asleep or gives no signal does not light up over its mail: it has not read it.
	const heat = mood === "offline" || mood === "unknown" ? undefined : (hot ?? undefined);
	const second = level === "observed" ? secondLine(s) : null;
	const tools = s.active_tools ?? [];
	const since = s.state_since ? Date.now() - toMs(s.state_since) : NaN;
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.min(1, ctx.tokens / ctx.window) : null;
	const age = mood === "offline" || mood === "unknown" || Number.isNaN(since) || since < 0 ? "" : waited(since);
	// What waits for the user, or is blocked, steps out of the line under an amber mark; its plate says why, and how long.
	const out = !!second?.amber;
	const quiet = isQuiet(s);
	// Its task, or what it waits for, or why it is blocked.
	const line = second?.text ?? "";
	const word = state === "unknown" ? "no signal" : state;
	const about = [
		name,
		s.id,
		word,
		s.harness,
		s.presence?.model,
		under ? "under " + under : "",
		lead ? "lead" : "",
		age ? word + " " + age : "",
		quiet ? "idle with a task for " + age : "",
		s.queued ? s.queued + " in the inbox (agm inbox)" : "",
		mail ? mail + " messages in the last 20s" : "",
		heat === "fire" ? "on fire" : heat ? "busy with mail" : "",
		tools.length ? "tools in use: " + tools.join(", ") + " (agm inspect)" : "",
		used !== null ? "context " + Math.round(used * 100) + "% of " + ctx!.window.toLocaleString() + " (agm observe)" : "",
	]
		.filter(Boolean)
		.join(", ");
	// Each figure blinks out of step with its neighbours: the id decides when.
	const sum = [...s.id].reduce((a, c) => a + c.charCodeAt(0), 0);
	const blink = (sum - Math.floor(sum / 60) * 60) / 10;
	// The arm swings about the shoulder: it hangs at 0 degrees, is cocked beside the head at 150, lets go at 215, and
	// has come round to where it hangs at 360. The hand is drawn where the arm ends and follows the same swing.
	useLayoutEffect(() => {
		if (!act) return; // a gesture under way runs its course
		const id = act.key + act.kind;
		if (gesture.current === id) return;
		gesture.current = id;
		playing.current.splice(0).forEach((a) => a.cancel());
		const svg = stand.current?.querySelector("svg.buddy");
		if (calm() || !svg) return;
		const side = act.side;
		const arm = svg.querySelector<SVGElement>(side > 0 ? ".arm.r" : ".arm.l"),
			palm = svg.querySelector<SVGElement>(side > 0 ? ".palm.r" : ".palm.l"),
			gaze = svg.querySelector<SVGElement>(".gaze");
		if (!arm || !palm || !gaze) return;
		const base = mood === "busy" ? 30 : mood === "waiting" && side > 0 ? -24 : 0;
		const drawn: [number, number] = [Number(palm.dataset.x), Number(palm.dataset.y)];
		const on = (d: number): [number, number] => [
			24 + side * (14.75 - 10.5 * Math.sin((d * Math.PI) / 180)),
			28.5 + 10.5 * Math.cos((d * Math.PI) / 180),
		];
		const play = (target: Element, frames: Keyframe[], ms: number, fill: FillMode = "none") => playing.current.push(target.animate(frames, { duration: ms, fill }));
		// A stop: when, the arm's angle, the easing on to the next stop, and how far the hand closes.
		type Stop = [number, number, string?, number?];
		const swing = (stops: Stop[], ms: number, fill: FillMode = "none") => {
			const last = stops.length - 1;
			play(
				arm,
				stops.map(([t, d, easing], i) => ({ transform: "rotate(" + (d * side).toFixed(1) + "deg)", offset: t / ms, ...(easing && i < last ? { easing } : {}) })),
				ms,
				fill,
			);
			play(
				palm,
				stops.map(([t, d, easing, grip], i) => {
					const p = on(d);
					return { transform: "translate(" + (p[0] - drawn[0]).toFixed(2) + "px, " + (p[1] - drawn[1]).toFixed(2) + "px)" + (grip ? " scale(" + grip + ")" : ""), offset: t / ms, ...(easing && i < last ? { easing } : {}) };
				}),
				ms,
				fill,
			);
		};
		const glance = (stops: [number, number, number][], ms: number, fill: FillMode = "none") =>
			play(gaze, stops.map(([t, x, y]) => ({ transform: "translate(" + (x * side).toFixed(2) + "px, " + y + "px)", offset: t / ms })), ms, fill);
		if (act.kind === "throw") {
			// Wind up behind the head, let go, and let the arm come round to where it hangs.
			swing([
				[0, base, "ease-out"],
				[230, 150, "ease-in"],
				[370, 215, "ease-out"],
				[470, 209, "ease-in-out"],
				[780, 360 + base],
			], 780);
			glance([
				[0, 0, 0],
				[230, 1.5, -1.1],
				[470, 1.5, -1.1],
				[780, 0, 0],
			], 780);
		} else if (act.kind === "reach") {
			// The hand goes up toward the plane that is coming, and waits there.
			swing([
				[0, base, "ease-out"],
				[240, 215],
			], 240, "forwards");
			glance([
				[0, 0, 0],
				[240, 1.5, -1.4],
			], 240, "forwards");
		} else {
			// The hand closes on the plane, brings it down in front, and rests.
			swing([
				[0, 215, "ease-in-out"],
				[70, 215, "ease-in-out", 1.3],
				[110, 215, undefined, 1],
				[290, 395, "ease-in-out"],
				[540, 360 + base, "ease-in-out"],
			], 540);
			glance([
				[0, 1.5, -1.4],
				[110, 1.5, -1.4],
				[290, 0.5, 1.6],
				[540, 0, 0],
			], 540);
		}
	}, [act, mood]);
	// A note landing makes the figure hop, higher the more mail keeps coming, unless the reader asked for less motion.
	useEffect(() => {
		if (!hit || calm()) return;
		stand.current?.animate(
			[
				{ transform: "scale(1.05, 0.92) translateY(1px)" },
				{ transform: "translateY(" + (heat === "fire" ? -10 : heat ? -7 : -5) + "px) scale(0.97, 1.05)", offset: 0.36 },
				{ transform: "scale(1.05, 0.93)", offset: 0.74 },
				{ transform: "none" },
			],
			{ duration: 680, easing: "ease-out" },
		);
	}, [hit, heat]);
	// A figure new to the shelf drops onto it.
	const landed = useRef(false);
	useEffect(() => {
		if (!born || landed.current || calm()) return;
		landed.current = true;
		stand.current?.animate(
			[
				{ transform: "translateY(-26px)", opacity: 0 },
				{ transform: "translateY(0) scale(1.08, 0.88)", opacity: 1, offset: 0.62 },
				{ transform: "scale(0.98, 1.04)", offset: 0.8 },
				{ transform: "none" },
			],
			{ duration: 620, easing: "cubic-bezier(0.16, 1, 0.3, 1)" },
		);
	}, [born]);
	return (
		<li className="slot" data-id={s.id}>
			<button
				type="button"
				className="figure"
				data-level={level}
				data-state={state}
				data-lead={lead || undefined}
				data-out={out || undefined}
				data-dim={dim || undefined}
				data-point={pointed || undefined}
				data-heat={heat || undefined}
				data-mail={mail || undefined}
				aria-pressed={selected || undefined}
				aria-label={about}
				tabIndex={tabStop ? 0 : -1}
				onFocus={() => onFocus(s.id)}
				onPointerEnter={(e) => e.pointerType === "mouse" && onPeek(s.id)}
				onPointerLeave={() => onPeek(null)}
				onClick={() => onSelect(s.id)}
			>
				<span className="stand" ref={stand}>
					<i className="glow" style={{ "--kit": kitOf(harnessOf(s)).c } as CSSProperties} />
					<Buddy harness={harnessOf(s)} mood={mood} lead={lead} blink={blink} expr={heat === "fire" ? "joy" : heat ? "glad" : undefined} look={look} heat={heat && heat !== "glad" ? heat : undefined} />
					{out ? (
						<span className="ping" aria-hidden="true">
							!
						</span>
					) : null}
				</span>
				<span className="plate" aria-hidden="true">
					<b className="name">{name}</b>
					{line ? (
						<span className={out ? "line amber" : "line"}>
							{line}
							{out && age ? " · " + age : ""}
						</span>
					) : null}
					{s.queued ? <i className="queue">{s.queued > 99 ? "99+" : s.queued}</i> : null}
					{quiet ? (
						<i className="quiet" aria-hidden="true">
							<svg width="12" height="12" viewBox="0 0 12 12">
								<circle cx="6" cy="6" r="5" fill="none" stroke="currentColor" strokeWidth="1.5" />
								<path d="M6 3.2V6l1.9 1.4" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
							</svg>
						</i>
					) : null}
					{used !== null ? <i className="gauge" data-high={used >= 0.8 || undefined} style={{ "--used": used } as CSSProperties} /> : null}
				</span>
			</button>
		</li>
	);
}
