import { Handle, Position, type NodeProps } from "@xyflow/react";
import { stateOf } from "../model";
import type { AgentType } from "./MeshBoard";

export function AgentNode({ data }: NodeProps<AgentType>) {
	const s = data.session;
	const name = s.name || s.id;
	const state = stateOf(s);
	return (
		<article className="agent" data-state={state} data-dim={data.dim || undefined} title={name}>
			<div className="screen">
				<h3>{name}</h3>
				<p>
					<i className="led" />
					<span>
						{s.harness || "agent"} · {state}
						{s.role?.name ? ` · ${s.role.name}` : ""}
					</span>
				</p>
			</div>
			{/* React Flow needs one handle per side to place a cable; the jacks are drawn on the cable. */}
			<Handle type="source" position={Position.Right} id="out" className="jack" />
			<Handle type="target" position={Position.Left} id="in" className="jack" />
			<div className="queue" data-empty={!s.queued || undefined}>
				<b key={s.queued}>{s.queued}</b>
				<span>queued</span>
			</div>
		</article>
	);
}
