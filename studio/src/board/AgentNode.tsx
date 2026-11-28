import { Handle, Position, type NodeProps } from "@xyflow/react";
import { stateOf, type Session } from "../model";
import type { AgentType } from "./MeshBoard";

/** The whole self-declared task, for tooltips. */
const blockedTitle = (t: NonNullable<Session["task"]>) =>
	`${t.summary}${t.waiting_for ? ` — waiting for ${t.waiting_for}` : ""} (agm task)`;

/** The id of the hidden description a housing points at. */
export const descId = (id: string) => "about-" + id.replace(/\W/g, "_");

export function AgentNode({ id, data }: NodeProps<AgentType>) {
	const s = data.session;
	const name = s.name || s.id;
	const state = stateOf(s);
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.min(1, ctx.tokens / ctx.window) : null;
	// The state leads, so a long harness name never hides it. The line leaves out "unknown"; the accessible name still says it.
	const line = [state === "unknown" ? "" : state, s.harness || "agent", s.role?.name ?? ""].filter(Boolean).join(" · ");
	// Only a blocked task takes room on the housing; work in progress is the agent's normal state.
	const blocked = s.task?.state === "blocked" ? s.task : null;
	return (
		<article
			className="agent"
			data-state={state}
			data-dim={data.dim || undefined}
			data-blip={data.blip || undefined}
			data-floating={data.float || undefined}
			title={`${name} · ${s.id}`}
			aria-describedby={data.about ? descId(id) : undefined}
		>
			{data.about ? (
				<span id={descId(id)} className="sr-only">
					{data.about}
				</span>
			) : null}
			<div className="screen">
				<h3>{name}</h3>
				<p>
					<i className="led" title={`${state} (agm list)`} />
					<span>{line}</span>
				</p>
				{blocked ? (
					<b className="task" data-state="blocked" title={blockedTitle(blocked)}>
						blocked
					</b>
				) : null}
				{blocked ? (
					<span className="blocked-for" title={blockedTitle(blocked)}>
						{blocked.waiting_for || blocked.summary}
					</span>
				) : null}
				{used !== null ? (
					<i
						className="gauge"
						data-high={used >= 0.8 || undefined}
						style={{ width: `${Math.round(used * 100)}%` }}
						title={`Context ${ctx?.tokens} of ${ctx?.window} tokens (agm observe)`}
					/>
				) : null}
			</div>
			{/* React Flow needs one handle per side to place a cable; the jacks are drawn on the cable. */}
			<Handle type="source" position={Position.Right} id="out" className="jack" />
			<Handle type="target" position={Position.Left} id="in" className="jack" />
			<div className="queue" data-empty={!s.queued || undefined} title={`${s.queued} in the inbox (agm inbox)`}>
				<b key={s.queued}>{s.queued}</b>
				<span>queued</span>
			</div>
		</article>
	);
}
