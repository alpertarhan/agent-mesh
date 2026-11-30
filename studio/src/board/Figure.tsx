import { memo, useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from "react";
import { airOf, toMs, waited, type Note } from "../layout";
import { harnessOf, isQuiet, levelOf, secondLine, stateOf, type Heat, type Session } from "../model";
import { Buddy, kitOf, type Mood } from "./Buddy";

const MOODS: Mood[] = ["busy", "idle", "waiting", "offline", "unknown"];
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

/** What a figure does with its hands for a note in the air: throw it toward a figure on one side, reach for one, or catch it and bring it down. */
export type Act = {
	kind: "throw" | "reach" | "catch" | "place";
	key: string;
	side: 1 | -1;
	/** the kind of note it is for: each is wound up, thrown and taken differently */
	note?: Note["kind"];
};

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
	/** the last note that landed at this figure: it hops, and shows what it makes of a question or of the answer */
	hit?: { at: number; kind: Note["kind"] };
	act?: Act;
	/** how much mail reached it in the last twenty seconds */
	mail?: number;
	heat?: Heat | null;
	/** it joined the mesh while the board was open: it drops onto the shelf, unless the one that spawned it sets it down */
	born?: boolean;
	/** the side its eyes go to while its hands are still */
	look?: "l" | "r";
	onFocus: (id: string) => void;
	onSelect: (id: string) => void;
	/** the pointer came to the figure, or left it */
	onPeek: (id: string | null) => void;
};

/** One agent on the shelf: a figure that shows how it is doing, and its nameplate on the shelf front. */
export const Figure = memo(function Figure({ s, under, lead, dim, selected, pointed, tabStop, hit, act, mail = 0, heat: hot, born, look, onFocus, onSelect, onPeek }: Props) {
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
	// Idle in a harness that nothing wakes: it sleeps, and its mail waits in the inbox for a prompt.
	const asleep = mood === "idle" && !!s.mail && s.mail !== "push";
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
				asleep ? (s.mail === "inbox" ? "asleep: reads mail only when it runs agm inbox" : "asleep: reads mail at its next prompt; nothing wakes it") : "",
		tools.length ? "tools in use: " + tools.join(", ") + " (agm inspect)" : "",
		used !== null ? "context " + Math.round(used * 100) + "% of " + ctx!.window.toLocaleString() + " (agm inspect)" : "",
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
			// Wind up behind the head, let go as the plane leaves, and let the arm come round to where it hangs. An ask is
			// wound up slowly, with a hold before it; a reply is a flick.
			const w = airOf(act.note ?? "send", true)[0];
			swing([
				[0, base, "ease-out"],
				[w * 0.62, 150, "ease-in"],
				[w * 0.8, 150, "ease-in-out"],
				[w, 215, "ease-out"],
				[w + 100, 209, "ease-in-out"],
				[w + 520, 360 + base],
			], w + 520);
			glance([
				[0, 0, 0],
				[w * 0.62, 1.5, -1.1],
				[w + 100, 1.5, -1.1],
				[w + 520, 0, 0],
			], w + 520);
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
		} else if (act.kind === "place") {
			// A spawned agent: the hand lifts a small figure from the chest and sets it down on the plank.
			swing([[0, base, "ease-out"], [200, 215], [340, 215, "ease-in-out", 1.3], [700, 395, "ease-in-out", 1], [1000, 360 + base]], 1000);
			glance([[0, 0, 0], [200, 1.2, -1.2], [340, 1.2, -1.2], [700, 0.6, 1.9], [1000, 0, 0]], 1000);
		} else if (act.note === "ask") {
			// A question: the hand closes on the plane, brings it up beside the face to read, and only then rests.
			swing([[0, 215, "ease-in-out"], [70, 215, "ease-in-out", 1.3], [110, 215, undefined, 1], [300, 128, "ease-in-out"], [820, 126, "ease-in-out"], [1060, 360 + base]], 1060);
			glance([[0, 1.5, -1.4], [110, 1.5, -1.4], [300, 1.2, 0.6], [820, 1.2, 0.6], [1060, 0, 0]], 1060);
		} else if (act.note === "reply") {
			// The answer: the hand closes on it and punches the air.
			swing([[0, 215, "ease-in-out"], [70, 215, "ease-in-out", 1.3], [110, 215, undefined, 1], [210, 150, "ease-out"], [340, 168, "ease-in-out"], [680, 360 + base]], 680);
			glance([[0, 1.5, -1.4], [110, 1.5, -1.4], [210, 1.2, -2], [680, 0, 0]], 680);
		} else {
			// A plain note: the hand closes on the plane, brings it down in front, and rests.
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
	// What it makes of the note that just landed: a question to answer, or the answer it waited for. It shows for a moment.
	const [say, setSay] = useState<{ kind: Note["kind"]; key: number } | null>(null);
	useEffect(() => {
		if (!hit || hit.kind === "send" || calm()) return;
		setSay({ kind: hit.kind, key: hit.at });
		const id = window.setTimeout(() => setSay(null), 2600);
		return () => window.clearTimeout(id);
	}, [hit]);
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
				data-asleep={asleep || undefined}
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
					<Buddy harness={harnessOf(s)} mood={mood} lead={lead} blink={blink} expr={heat === "fire" ? "joy" : heat ? "glad" : undefined} look={look} heat={heat && heat !== "glad" ? heat : undefined} sleep={asleep} />
					{out ? (
						<span className="ping" aria-hidden="true">
							!
						</span>
					) : null}
				</span>
				{say ? (
					<span className="say" data-kind={say.kind} key={say.key} aria-hidden="true">
						{say.kind === "ask" ? "?" : "✓"}
					</span>
				) : null}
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
});
