import { toMs, waited } from "../layout";
import { clock, levelOf, stateOf, type Session, type Traffic } from "../model";

type Props = {
	s: Session;
	/** the newest rows on hand */
	rows: Traffic[];
	/** how much mail reached it in the last twenty seconds */
	mail?: number;
	names: (id: string) => string;
	/** sets where the card stands: under the figure, or over it when the window ends below */
	place: (el: HTMLElement | null) => void;
};

/** The card over a figure that is pointed at: what its agent is doing, and its latest messages. It sends nothing. */
export function Peek({ s, rows, mail, names, place }: Props) {
	const name = s.name || s.id;
	const level = levelOf(s);
	const state = level === "observed" ? stateOf(s) : level === "linked" ? "no signal" : "offline";
	const since = s.state_since ? Date.now() - toMs(s.state_since) : NaN;
	const age = state === "offline" || state === "no signal" || Number.isNaN(since) || since < 0 ? "" : waited(since);
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.round((ctx.tokens / ctx.window) * 100) : null;
	const tools = s.active_tools ?? [];
	const task = s.task?.summary || s.task?.waiting_for || "";
	const facts = [
		s.id,
		s.harness,
		s.presence?.model,
		s.queued ? s.queued + " in the inbox" : "",
		mail ? mail + " in the last 20s" : "",
		used !== null ? `context ${used}% of ${ctx!.window.toLocaleString()}` : "",
		tools.length ? "tools: " + tools.join(", ") : "",
	]
		.filter(Boolean)
		.join(" · ");
	// The newest three rows this agent is in, as the tape holds them.
	const last = rows.filter((t) => t.from === s.id || t.to === s.id).slice(0, 3);
	return (
		<aside className="peek" role="note" aria-label={`About ${name}`} ref={place}>
			<header>
				<b className="peek-name">{name}</b>
				<span className="peek-state" data-state={state}>
					{state}
					{age ? " · " + age : ""}
				</span>
			</header>
			<p className="peek-meta">{facts}</p>
			{task ? <p className="peek-task">{task}</p> : null}
			{last.length ? (
				<ul className="peek-list">
					{last.map((t) => (
						<li key={t.id}>
							<time dateTime={t.at}>{clock(t.at).slice(0, 5)}</time>
							<span className="peek-way">
								{t.from === s.id ? "to " : "from "}
								{names(t.from === s.id ? t.to : t.from)}
							</span>
							<span className="peek-preview">{t.preview || "No text"}</span>
						</li>
					))}
				</ul>
			) : null}
			<p className="peek-hint">Enter opens the tray</p>
		</aside>
	);
}
