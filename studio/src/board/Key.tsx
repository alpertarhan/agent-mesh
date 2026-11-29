import { useEffect, useRef } from "react";

/** The key to the board: what each stamp and number means, in the words of the agm commands that say the same. */
const KEY: [string, string][] = [
	["Busy, Idle", "The state its harness reported, and for how long (agm list)."],
	["Waiting", "It waits for someone: the line under the stamp says for what. Amber, and listed at the pass."],
	["No signal", "Reachable, but reporting nothing (agm list: connected)."],
	["Offline", "Nothing is attached to it; only its mailbox is known."],
	["Red number", "Messages waiting in its inbox (agm inbox)."],
	["under …", "The lead it reports to (agm report-to, or the agent that spawned it)."],
	["Ask, Reply, Send", "The three kinds of message. A ticket rides the rail from the sender to the receiver, then hangs there."],
	["Sent, Seen, Awaiting reply, Replied", "What the broker confirmed about a ticket; a dash in the tape means no seen mark yet (agm track)."],
];

/** A native disclosure in the top bar: closed until asked for, keyboard and screen-reader ready as it is. */
export function Key() {
	const ref = useRef<HTMLDetailsElement>(null);
	// A disclosure shuts when the reader goes elsewhere, and Escape hands focus back to its summary.
	useEffect(() => {
		const away = (e: PointerEvent) => {
			if (ref.current?.open && !ref.current.contains(e.target as Node)) ref.current.open = false;
		};
		const key = (e: KeyboardEvent) => {
			if (e.key !== "Escape" || !ref.current?.open) return;
			ref.current.open = false;
			ref.current.querySelector<HTMLElement>("summary")?.focus();
		};
		document.addEventListener("pointerdown", away);
		window.addEventListener("keydown", key);
		return () => {
			document.removeEventListener("pointerdown", away);
			window.removeEventListener("keydown", key);
		};
	}, []);
	return (
		<details className="key" ref={ref}>
			<summary className="c" aria-label="What the stamps mean">
				Key
			</summary>
			<dl className="key-body">
				{KEY.map(([word, meaning]) => (
					<div key={word}>
						<dt>{word}</dt>
						<dd>{meaning}</dd>
					</div>
				))}
			</dl>
		</details>
	);
}
