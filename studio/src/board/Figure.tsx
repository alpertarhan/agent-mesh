import { useEffect, useRef, type CSSProperties } from "react";
import { toMs, waited } from "../layout";
import { harnessOf, isQuiet, levelOf, secondLine, stateOf, type Session } from "../model";
import { Buddy, type Mood } from "./Buddy";

const MOODS: Mood[] = ["busy", "idle", "waiting", "offline", "unknown"];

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
	onFocus: (id: string) => void;
	onSelect: (id: string) => void;
	/** the pointer came to the figure, or left it */
	onPeek: (id: string | null) => void;
};

/** One agent on the shelf: a figure that shows how it is doing, and its nameplate on the shelf front. */
export function Figure({ s, under, lead, dim, selected, pointed, tabStop, hit = 0, onFocus, onSelect, onPeek }: Props) {
	const stand = useRef<HTMLSpanElement>(null);
	const name = s.name || s.id;
	const level = levelOf(s);
	// Only a figure that hears from its agent shows the state it reported; one that is merely reachable shows none.
	const state = level === "observed" ? stateOf(s) : level === "linked" ? "unknown" : "offline";
	const mood = (MOODS.includes(state as Mood) ? state : "unknown") as Mood;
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
		tools.length ? "tools in use: " + tools.join(", ") + " (agm inspect)" : "",
		used !== null ? "context " + Math.round(used * 100) + "% of " + ctx!.window.toLocaleString() + " (agm observe)" : "",
	]
		.filter(Boolean)
		.join(", ");
	// Each figure blinks out of step with its neighbours: the id decides when.
	const sum = [...s.id].reduce((a, c) => a + c.charCodeAt(0), 0);
	const blink = (sum - Math.floor(sum / 60) * 60) / 10;
	// A note landing makes the figure hop once, unless the reader asked for less motion.
	useEffect(() => {
		if (!hit || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
		stand.current?.animate(
			[
				{ transform: "translateY(0)" },
				{ transform: "translateY(-5px)", offset: 0.3 },
				{ transform: "translateY(1px)", offset: 0.65 },
				{ transform: "translateY(0)" },
			],
			{ duration: 640, easing: "ease-out" },
		);
	}, [hit]);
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
				aria-pressed={selected || undefined}
				aria-label={about}
				tabIndex={tabStop ? 0 : -1}
				onFocus={() => onFocus(s.id)}
				onPointerEnter={(e) => e.pointerType === "mouse" && onPeek(s.id)}
				onPointerLeave={() => onPeek(null)}
				onClick={() => onSelect(s.id)}
			>
				<span className="stand" ref={stand}>
					<Buddy harness={harnessOf(s)} mood={mood} lead={lead} blink={blink} />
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
