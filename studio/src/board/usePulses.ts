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
};
/** Older messages are history, even when they reach Studio for the first time. */
const RECENT_MS = 15000;
const LIFE = TRAVEL_MS + 1100;

/**
 * A pulse per message that reaches Studio after the first snapshot: it leaves the
 * sender and docks at the receiver. The first snapshot is retained history and
 * spawns nothing.
 */
export function usePulses(inflow: Traffic[], links: Cable[], flowing: boolean) {
	const [pulses, setPulses] = useState<Pulse[]>([]);
	const known = useRef<Set<string> | null>(null);
	useEffect(() => {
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
	return pulses;
}
