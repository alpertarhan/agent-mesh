import { toMs, waited } from "../layout";
import { harnessOf, levelOf, secondLine, stateOf, type Session } from "../model";

const WORD: Record<string, string> = { busy: "Busy", idle: "Idle", waiting: "Waiting" };

type Props = {
	s: Session;
	/** the lead this label hangs under, by name */
	under?: string;
	/** a lead's label: its name set large */
	big?: boolean;
	dim: boolean;
	selected: boolean;
	pointed: boolean;
	onSelect: (id: string) => void;
};

/** One label on the rail: an agent, its state as a stamp, and what it is doing. */
export function Tag({ s, under, big, dim, selected, pointed, onSelect }: Props) {
	const name = s.name || s.id;
	const level = levelOf(s);
	// Only a label that hears from its agent shows the state it reported; one that is merely reachable shows no word.
	const state = level === "observed" ? stateOf(s) : level === "linked" ? "unknown" : "offline";
	const word = WORD[state] ?? (state === "unknown" ? "No signal" : "Offline");
	const second = level === "observed" ? secondLine(s) : null;
	const tools = s.active_tools ?? [];
	const since = s.state_since ? Date.now() - toMs(s.state_since) : NaN;
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.min(1, ctx.tokens / ctx.window) : null;
	const tool = tools.length ? tools[0] + (tools.length > 1 ? ` +${tools.length - 1}` : "") : "";
	const meta = [harnessOf(s), s.presence?.model, tool].filter(Boolean).join(" · ");
	const about = [
		name,
		s.id,
		state === "unknown" ? "no signal" : state,
		s.harness,
		s.presence?.model,
		under ? "under " + under : "",
		s.queued ? `${s.queued} in the inbox (agm inbox)` : "",
		tools.length ? `tools in use: ${tools.join(", ")} (agm inspect)` : "",
		used !== null ? `context ${Math.round(used * 100)}% of ${ctx!.window.toLocaleString()} (agm observe)` : "",
	]
		.filter(Boolean)
		.join(", ");
	return (
		<li className="slot" data-id={s.id}>
			<button
				type="button"
				className="tag"
				data-level={level}
				data-state={state}
				data-dim={dim || undefined}
				data-point={pointed || undefined}
				aria-pressed={selected || undefined}
				title={about}
				onClick={() => onSelect(s.id)}
			>
				<span className="face">
					<b className={big ? "name big" : "name"}>{name}</b>
					<span className="stamps">
						<span className="stamp" data-word={word}>
							{word}
						</span>
						{state !== "offline" && state !== "unknown" && !Number.isNaN(since) ? <time className="age">{waited(since)}</time> : null}
					</span>
					{second ? <span className={second.amber ? "line amber" : "line"}>{second.text}</span> : null}
					{meta ? <span className="meta">{meta}</span> : null}
					{under ? <span className="under">under {under}</span> : null}
					{used !== null ? <i className="gauge" data-high={used >= 0.8 || undefined} style={{ width: `${Math.round(used * 100)}%` }} /> : null}
				</span>
				{s.queued ? (
					<span className="queue" aria-label={`${s.queued} in the inbox`}>
						<span aria-hidden="true">{s.queued > 99 ? "99+" : s.queued}</span>
					</span>
				) : null}
			</button>
		</li>
	);
}
