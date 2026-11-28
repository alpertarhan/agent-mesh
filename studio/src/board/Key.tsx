import { useEffect, useRef } from "react";

const TITLE = "What the parts of a housing mean";
/** Where each note sits (side, top) and the leader from its first line to the part; x and y are the part's end of the leader. */
const NOTES = [
	{ at: "l", top: 5, text: "The agent's name. Its session id is in the tooltip.", line: "M196 14H208V48H238", x: 238, y: 48 },
	{ at: "l", top: 91, text: "What its harness last reported: busy, waiting, idle or error. Unknown when the harness does not say (agm list).", line: "M196 100H212V70H240", x: 240, y: 70 },
	{ at: "l", top: 173, text: "Share of the context window in use (agm observe). Amber from 80%.", line: "M196 182H218V88H244", x: 244, y: 88 },
	{ at: "r", top: 3, text: "blocked: the agent's own task statement and what it waits for (agm task).", line: "M444 12H332V36", x: 332, y: 36 },
	{ at: "r", top: 60, text: "Messages waiting in its inbox (agm inbox).", line: "M444 69H402", x: 402, y: 69 },
	{ at: "r", top: 118, text: "An unanswered ask waiting at this agent, with its age (agm wait).", line: "M444 127H329", x: 329, y: 127 },
	{ at: "r", top: 192, text: "One cable per pair that exchanged messages. It lights only while a message takes it.", line: "M444 201H322", x: 322, y: 201 },
] as const;

/** The "?" button and its popover: one housing drawn with the real parts, each named by a leader. */
export function Key({ open, onOpen }: { open: boolean; onOpen: (open: boolean) => void }) {
	const button = useRef<HTMLButtonElement>(null);
	const pop = useRef<HTMLDivElement>(null);
	useEffect(() => {
		if (!open) return;
		pop.current?.focus();
		const away = (e: Event) => {
			if (pop.current?.contains(e.target as Node) || button.current?.contains(e.target as Node)) return;
			onOpen(false);
			// A click on something focusable keeps its focus; a click on bare board hands it back.
			setTimeout(() => {
				if (document.activeElement === document.body) button.current?.focus();
			});
		};
		document.addEventListener("pointerdown", away, true);
		return () => document.removeEventListener("pointerdown", away, true);
	}, [open, onOpen]);
	return (
		<>
			<button
				ref={button}
				type="button"
				className="key-btn"
				aria-label={TITLE}
				aria-expanded={open}
				aria-haspopup="dialog"
				onClick={() => onOpen(!open)}
			>
				?
			</button>
			{open && (
				<div
					ref={pop}
					role="dialog"
					aria-label={TITLE}
					tabIndex={-1}
					className="key-pop nodrag nopan nowheel"
					onKeyDown={(e) => {
						if (e.key !== "Escape") return;
						e.stopPropagation();
						onOpen(false);
						button.current?.focus();
					}}
				>
					<div className="key-stage">
						<article className="agent" data-state="busy">
							<div className="screen">
								<h3>docs</h3>
								<p>
									<i className="led" />
									<span>busy · pi</span>
								</p>
								<b className="task" data-state="blocked">
									blocked
								</b>
								<i className="gauge" data-high style={{ width: "62%" }} />
							</div>
							<div className="queue">
								<b>3</b>
								<span>queued</span>
							</div>
						</article>
						<svg className="key-wire" width="640" height="262" viewBox="0 0 640 262" aria-hidden="true">
							<g className="cable">
								<path className="shadow" d="M320 109V229" />
								<path className="sheath" d="M320 109V229" />
								<path className="ribs" d="M320 109V229" />
								<path className="core" d="M320 109V229" />
								<g transform="translate(320 109) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g transform="translate(320 229) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g className="waiting" transform="translate(320 129)">
									<circle r="8" />
									<text y="3.5">1</text>
									<text className="age" x="-13" y="4" style={{ textAnchor: "end" }}>
										4m
									</text>
								</g>
							</g>
							{NOTES.map((n) => (
								<g key={n.line} className="leader">
									<path d={n.line} />
									<circle cx={n.x} cy={n.y} r="2.5" />
								</g>
							))}
						</svg>
						{NOTES.map((n) => (
							<p key={n.line} className="key-note" data-at={n.at} style={{ top: n.top }}>
								{n.text}
							</p>
						))}
					</div>
				</div>
			)}
		</>
	);
}
