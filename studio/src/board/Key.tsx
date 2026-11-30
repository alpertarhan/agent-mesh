import { useEffect, useRef } from "react";

/** The key to the board: what each figure, mark and number means, in the words of the agm commands that say the same. */
const KEY: [string, string][] = [
	["The figures", "One figure for each agent, standing on its team's shelf. Its colour and its chest mark name its harness (agm list)."],
	["Busy, Idle", "How its harness says it is. The line under its name is its task (agm task)."],
	["Amber line", "It waits for you, or its task is blocked: it steps out of the line under an amber mark, and the line says for what and for how long. It is at the pass too (agm list -state waiting; agm inspect for a blocked task)."],
	["No signal", "Reachable, but reporting nothing (agm list: connected)."],
	["Offline", "Nothing is attached to it: only its outline and its name are left."],
	["Pennant", "A lead. The agents on the same plank report to it, and the plank takes its colour (agm report-to, or the agent that spawned them)."],
	["Caption on a plank", "A crew named by its state or its harness (Team, Tree, State and Harness at the pass), or the agents pinned to the front shelf from their tray."],
	["Line on a plank", "Who leads whom: from a lead to each agent that reports to it (agm report-to); dotted, to the one it spawned (agm spawn). Drawn where both stand on the same shelf. The Tree arrangement keeps a whole family on one plank (agm list -tree)."],
	["– and +3 on a plank", "A crew folds behind one figure; the number says how many stand behind it."],
	["Small clock", "Idle with a task on its plate for twenty minutes or more: it may be finished without saying so (agm inspect)."],
	["Blue number", "Messages waiting in its inbox (agm inbox)."],
	["Asleep", "Idle in a harness that nothing wakes (Grok Build, Droid, Muse; crush and agy outside herdr). Nothing catches its mail: it drops into the inbox under the name and waits for a prompt (agm inspect: delivery)."],
	["Hairline under the name", "How full its context window is (agm inspect). Amber and pulsing near the top."],
	["Ask, Reply, Send", "The three kinds of message. A paper plane flies from the sender and lands as a note at the receiver's feet."],
	["Sent, Seen, Awaiting reply, Replied", "What the broker confirmed about a message: the word on its note, the last column on the tape. A dash means no seen mark yet (agm track)."],
	["Amber tape row", "An ask nobody has answered for ten minutes or more (agm history)."],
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
			<summary className="c" aria-label="What the board means">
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
