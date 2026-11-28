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
	return (
		<section className="feed" data-open={open || undefined} aria-label="Messages">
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
						<ol className="rows">
							{rows.map((m) => {
								const k = kind(m);
								const wait = state(m) === "awaiting reply";
								return (
									<li key={m.id}>
										<button
											type="button"
											className={`row ${k}${fresh.has(m.id) ? " fresh" : ""}`}
											aria-pressed={selected === m.id}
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
