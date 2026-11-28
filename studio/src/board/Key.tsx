import { useEffect, useRef } from "react";
import { Badge } from "./Badges";

const TITLE = "What the parts of a housing mean";
/** Each part of the specimen, numbered in reading order: x and y are the dot's place on the housing (196 x 104, drawn at SCALE). */
const SCALE = 1.5;
const PARTS = [
	{ text: "Name: the agent's name. Its session id is in the tooltip.", x: 70, y: 12 },
	{ text: "Lamp: lit while the session is connected (agm list).", x: 166, y: 8 },
	{ text: "Body: the metal case, tinted for its harness.", x: 190, y: 32 },
	{ text: "State and age: what it reports, how long; amber if waiting (agm list).", x: 118, y: 36 },
	{ text: "Second line: the task it declared; amber with its reason when blocked, or with what a waiting agent waits for.", x: 128, y: 56 },
	{ text: "Queue number: messages in its inbox; none, no number (agm inbox).", x: 148, y: 44 },
	{ text: "Tool line: the tools in use now, each with a lit lamp (agm inspect).", x: 112, y: 70 },
	{ text: "Display: what is happening now; dark if not connected.", x: 134, y: 22 },
	{ text: "Fuse: context in use, steel; amber from 80% (agm observe).", x: 124, y: 88 },
	{ text: "Badge: the harness's own mark, on a body tinted for it.", x: 14, y: 106 },
	{ text: "Harness engraving: the harness it runs in; blank if it names none.", x: 62, y: 106 },
	{ text: "Model tag: the model its harness reported; blank if none (agm observe).", x: 172, y: 106 },
	{ text: "Jack and plug: where a cable seats; out when only the mailbox is known.", x: 98, y: 113 },
	{ text: "Amber ring: an ask waiting at this agent, with its age (agm wait). Asks need their receiver, so they are amber; replies and sends are cyan.", x: 98, y: 133 },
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
						<div className="key-spec">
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
						<svg className="key-wire" width="196" height="230" viewBox="0 0 196 230" aria-hidden="true">
							<g className="cable">
								<path className="shadow" d="M98 113V213" />
								<path className="sheath" d="M98 113V213" />
								<path className="ribs" d="M98 113V213" />
								<path className="core" d="M98 113V213" />
								<g transform="translate(98 113) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g transform="translate(98 213) rotate(90)">
									<rect className="ferrule" x="-8" y="-5.5" width="13" height="11" rx="2.5" />
									<rect className="collar" x="3" y="-4" width="5" height="8" rx="1.5" />
								</g>
								<g className="waiting" transform="translate(98 133)">
									<circle r="11" />
									<text y="5">1</text>
									<text className="age" x="-17" y="5" style={{ textAnchor: "end" }}>
										4m
									</text>
								</g>
							</g>
							</svg>
						</div>
						{PARTS.map((n, i) => (
							<i key={n.text} className="key-dot" style={{ left: 8 + n.x * SCALE, top: 8 + n.y * SCALE }} aria-hidden="true">
								{i + 1}
							</i>
						))}
						<ol className="key-list">
							{PARTS.map((n, i) => (
								<li key={n.text}>
									<i className="key-dot" aria-hidden="true">
										{i + 1}
									</i>
									{n.text}
								</li>
							))}
						</ol>
					</div>
				</div>
			)}
		</>
	);
}
