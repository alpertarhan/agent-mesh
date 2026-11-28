import { useEffect, useRef } from "react";
import { Badge } from "./Badges";

const TITLE = "What the parts of a housing mean";
/** Where each note sits (side, top) and the leader from its first line to the part; x and y are the part's end of the leader. */
/** The housing sits at X0, Y0 in the stage; each note names a part and ends in a leader to a point (x, y) of the housing. */
const X0 = 262;
const Y0 = 150;
const STEP = 58;
const LEFT = [
	{ text: "Name: the agent's name. Its session id is in the tooltip.", x: 40, y: 12 },
	{ text: "State and age: what it reports, how long; amber if waiting (agm list).", x: 60, y: 34 },
	{ text: "Second line: the task it declared; amber with its reason when blocked, or with what a waiting agent waits for.", x: 80, y: 53 },
	{ text: "Tool line: the tools in use now, each with a lit lamp (agm inspect).", x: 60, y: 70 },
	{ text: "Fuse: context in use, steel; amber from 80% (agm observe).", x: 60, y: 85 },
	{ text: "Badge: the harness's own mark, on a body tinted for it.", x: 15, y: 97 },
	{ text: "Harness engraving: the harness it runs in; blank if it names none.", x: 50, y: 97 },
];
const RIGHT = [
	{ text: "Lamp: lit while the session is connected (agm list).", x: 180, y: 10 },
	{ text: "Body: the metal case, tinted for its harness.", x: 193, y: 40 },
	{ text: "Queue number: messages in its inbox; none, no number (agm inbox).", x: 170, y: 51 },
	{ text: "Display: what is happening now; dark if not connected.", x: 130, y: 76 },
	{ text: "Model tag: the model its harness reported; blank if none (agm observe).", x: 160, y: 97 },
	{ text: "Jack and plug: where a cable seats; out when only the mailbox is known.", x: 98, y: 113 },
	{ text: "Amber ring: an ask waiting at this agent, with its age (agm wait). Asks need their receiver, so they are amber; replies and sends are cyan.", x: 98, y: 133 },
];
const NOTES = [
	...LEFT.map((n, i) => ({ ...n, at: "l" as const, top: i * STEP, line: `M240 ${i * STEP + 9}H${246 + 4 * i}V${Y0 + n.y}H${X0 + n.x}` })),
	...RIGHT.map((n, i) => ({ ...n, at: "r" as const, top: i * STEP, line: `M480 ${i * STEP + 9}H${474 - 4 * i}V${Y0 + n.y}H${X0 + n.x}` })),
];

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
						e.nativeEvent.stopPropagation(); // the tray behind it stays open
						onOpen(false);
						button.current?.focus();
					}}
				>
					<div className="key-stage">
						<article className="agent" data-state="busy" data-level="observed" data-harness="pi">
							<h3>docs</h3>
							<i className="link" />
							<div className="screen">
								<p className="hero">
									<i className="led" />
									<span>busy</span>
									<time>12m</time>
								</p>
								<p className="task">
									<span>Frame-based limits</span>
								</p>
								<p className="tools">
									<span>
										<i /> read
									</span>
									<span>
										<i /> bash
									</span>
								</p>
								<i className="gauge" data-high style={{ width: "62%" }} />
							</div>
							<div className="queue">
								<b>3</b>
								<span>queued</span>
							</div>
							<Badge harness="pi" />
							<div className="engraving">
								<span className="engrave">pi</span>
								<span className="model">glm-5.4</span>
							</div>
						</article>
						<svg className="key-wire" width="720" height="420" viewBox="0 0 720 420" aria-hidden="true">
							<g className="cable">
								<path className="shadow" d="M360 263V363" />
								<path className="sheath" d="M360 263V363" />
								<path className="ribs" d="M360 263V363" />
								<path className="core" d="M360 263V363" />
								<g transform="translate(360 263) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g transform="translate(360 363) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g className="waiting" transform="translate(360 283)">
									<circle r="11" />
									<text y="5">1</text>
									<text className="age" x="-17" y="5" style={{ textAnchor: "end" }}>
										4m
									</text>
								</g>
							</g>
							{NOTES.map((n) => (
								<g key={n.text} className="leader">
									<path d={n.line} />
									<circle cx={X0 + n.x} cy={Y0 + n.y} r="2.5" />
								</g>
							))}
						</svg>
						{NOTES.map((n) => (
							<p key={n.text} className="key-note" data-at={n.at} style={{ top: n.top }}>
								{n.text}
							</p>
						))}
					</div>
				</div>
			)}
		</>
	);
}
