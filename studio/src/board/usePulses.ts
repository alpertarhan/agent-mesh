import { useEffect, useRef, useState } from "react";
import { pairKey, type Cable } from "../layout";
import { kind, type Kind, type Traffic } from "../model";
import { TRAVEL_MS } from "../useStudio";

export type Pulse = {
	id: string;
	key: string;
	/** from cable.a to cable.b; otherwise the other way */
	forward: boolean;
	kind: Kind;
	preview: string;
	at: number;
	/** A replay of a message picked from the feed: no rider and no ripple. */
	ghost?: boolean;
};
/** A replayed message waits for the inspector and the refit that opened with it. */
const LEAD = 420;
/** Older messages are history, even when they reach Studio for the first time. */
const RECENT_MS = 15000;
const LIFE = TRAVEL_MS + 1100;

/**
 * A pulse per message that reaches Studio after the first snapshot: it leaves the
 * sender and docks at the receiver. The first snapshot is retained history and
 * spawns nothing.
 */
export function usePulses(inflow: Traffic[] | null, links: Cable[], flowing: boolean, replay: Traffic | null) {
	const [pulses, setPulses] = useState<Pulse[]>([]);
	const known = useRef<Set<string> | null>(null);
	useEffect(() => {
		if (!inflow) return; // nothing has arrived yet; the first snapshot is history
		if (!known.current) known.current = new Set(inflow.map((t) => t.id));
		else {
			const seen = known.current;
			const now = Date.now();
			const fresh = inflow.filter(
				(t) => !seen.has(t.id) && now - Date.parse(t.at) < RECENT_MS,
			);
			for (const t of fresh) seen.add(t.id);
			if (flowing && fresh.length) {
				const started = performance.now();
				const add: Pulse[] = [];
				for (const t of fresh) {
					const cable = links.find((l) => l.key === pairKey(t.from, t.to));
					if (cable)
						add.push({
							id: t.id,
							key: cable.key,
							forward: cable.a === t.from,
							kind: kind(t),
							preview: t.preview ?? "",
							at: started,
						});
				}
				if (add.length) {
					setPulses((p) => [...p, ...add]);
					// Deliberately not cleaned up: an earlier batch must still expire.
					setTimeout(
						() => setPulses((p) => p.filter((x) => !add.includes(x))),
						LIFE,
					);
				}
			}
		}
	}, [inflow, links, flowing]);

	// A message picked from the feed travels its cable once more, so the eye finds it.
	const replayed = useRef<string | null>(null);
	useEffect(() => {
		if (!replay || replayed.current === replay.id) return;
		replayed.current = replay.id;
		const cable = links.find((l) => l.key === pairKey(replay.from, replay.to));
		if (!cable) return;
		const ghost: Pulse = {
			id: "ghost:" + replay.id,
			key: cable.key,
			forward: cable.a === replay.from,
			kind: kind(replay),
			preview: "",
			at: performance.now() + (matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : LEAD),
			ghost: true,
		};
		setPulses((p) => [...p, ghost]);
		// Deliberately not cleaned up: the ghost must still expire.
		setTimeout(() => setPulses((p) => p.filter((x) => x !== ghost)), LIFE);
	}, [replay, links]);
	return pulses;
}
