import { Handle, Position, type NodeProps } from "@xyflow/react";
import { stateOf } from "../model";
import type { AgentType } from "./MeshBoard";

export function AgentNode({ data }: NodeProps<AgentType>) {
	const s = data.session;
	const name = s.name || s.id;
	const state = stateOf(s);
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.min(1, ctx.tokens / ctx.window) : null;
	const task = s.task?.state === "working" || s.task?.state === "blocked" ? s.task.state : null;
	return (
		<article
			className="agent"
			data-state={state}
			data-dim={data.dim || undefined}
			data-blip={data.blip || undefined}
			data-floating={data.float || undefined}
			title={`${name} · ${s.id}`}
		>
			<div className="screen">
				<h3>{name}</h3>
				<p>
					<i className="led" title={`${state} (agm list)`} />
					<span>
						{s.harness || "agent"} · {state}
						{s.role?.name ? ` · ${s.role.name}` : ""}
					</span>
				</p>
				{task ? (
					<b className="task" data-state={task} title={`${s.task?.summary} (agm task)`}>
						{task}
					</b>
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
