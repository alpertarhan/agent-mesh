import { useRef, useState, type KeyboardEvent } from "react";
import { Arrow, IconChevron } from "./icons";
import { clock, kind, type Traffic } from "./model";

type Props = {
	/** newest first, already filtered */
	rows: Traffic[];
	/** before filtering */
	total: number;
	names: (id: string) => string;
	selected: string | null;
	fresh: Set<string>;
	open: boolean;
	empty: string;
	onToggle: () => void;
	onPick: (id: string) => void;
	state: (m: Traffic) => string;
};

export function Feed({ rows, total, names, selected, fresh, open, empty, onToggle, onPick, state }: Props) {
	// One Tab stop for the list: the row the arrow keys are on, else the selected row, else the first.
	const [cursor, setCursor] = useState<string | null>(null);
	const list = useRef<HTMLOListElement>(null);
	const has = (id: string | null) => !!id && rows.some((m) => m.id === id);
	const stop = has(cursor) ? cursor : has(selected) ? selected : rows[0]?.id;
	const onKeys = (e: KeyboardEvent<HTMLOListElement>) => {
		const all = [...(list.current?.querySelectorAll<HTMLElement>(".row") ?? [])];
		const at = all.indexOf(document.activeElement as HTMLElement);
		const to =
			e.key === "ArrowDown" ? at + 1 : e.key === "ArrowUp" ? at - 1 : e.key === "Home" ? 0 : e.key === "End" ? all.length - 1 : null;
		if (to === null || at < 0) return;
		e.preventDefault();
		all[Math.max(0, Math.min(all.length - 1, to))]?.focus();
	};
	return (
		<section id="messages" className="feed" data-open={open || undefined} aria-label="Messages">
			<header className="feed-head">
				<button type="button" className="feed-toggle" aria-expanded={open} onClick={onToggle}>
					<IconChevron down={open} />
					<span className="feed-title">Messages</span>
					<span className="count">{rows.length === total ? total : `${rows.length} of ${total}`}</span>
				</button>
				<span className="feed-note">Newest first. Select a message to read it in full. A dash means no seen mark yet.</span>
			</header>
			{open && (
				<div className="feed-body">
					{rows.length ? (
						<ol
							ref={list}
							className="rows"
							onKeyDown={onKeys}
							onBlur={(e) => {
								if (!e.currentTarget.contains(e.relatedTarget)) setCursor(null);
							}}
						>
							{rows.map((m) => {
								const k = kind(m);
								const wait = state(m) === "awaiting reply";
								return (
									<li key={m.id}>
										<button
											type="button"
											className={`row ${k}${fresh.has(m.id) ? " fresh" : ""}`}
											aria-pressed={selected === m.id}
											tabIndex={m.id === stop ? 0 : -1}
											onFocus={() => setCursor(m.id)}
											onClick={() => onPick(m.id)}
										>
											<time dateTime={m.at}>{clock(m.at)}</time>
											<span className="route">
												{names(m.from)} <Arrow /> {names(m.to)}
											</span>
											<span className="kind">
												<i className="dot" data-kind={k} />
												{k}
											</span>
											<span className="preview">{m.preview || "No text"}</span>
											<span className="state" data-wait={wait || undefined}>
												{state(m) === "unseen" ? (
													<span role="img" aria-label="unseen">
														–
													</span>
												) : (
													state(m)
												)}
											</span>
										</button>
									</li>
								);
							})}
						</ol>
					) : (
						<p className="feed-empty">{empty}</p>
					)}
				</div>
			)}
		</section>
	);
}
