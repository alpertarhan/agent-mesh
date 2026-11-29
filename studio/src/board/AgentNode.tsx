import { Handle, Position, type NodeProps } from "@xyflow/react";
import { toMs } from "../layout";
import { levelOf, needsYou, secondLine, stateOf } from "../model";
import { Badge } from "./Badges";
import { waited } from "./CableEdge";
import { harnessKey } from "./finish";
import type { AgentType } from "./MeshBoard";

/** The id of the hidden description a housing points at. */
export const descId = (id: string) => "about-" + id.replace(/\W/g, "_");

export function AgentNode({ id, data }: NodeProps<AgentType>) {
	const s = data.session;
	const name = s.name || s.id;
	const level = levelOf(s);
	// Only an observed session shows its reported state; a linked one has no fresh word to show.
	const state = level === "observed" ? stateOf(s) : level === "mailbox" ? "offline" : "unknown";
	const ctx = s.presence?.context;
	const used = ctx && ctx.window > 0 ? Math.min(1, ctx.tokens / ctx.window) : null;
	const since = s.state_since ? Date.now() - toMs(s.state_since) : NaN;
	const age = Number.isNaN(since) ? null : <time>{waited(since)}</time>;
	const second = level === "observed" ? secondLine(s) : null;
	const tools = s.active_tools ?? [];
	const tool = tools.length ? tools[0] + (tools.length > 1 ? ` +${tools.length - 1}` : "") : "";
	const toolsTitle = `Tools in use: ${tools.join(", ")}`;
	// Waiting and a blocked task need someone; a housing that reports nothing cannot say so.
	const need = needsYou(s);
	return (
		<article
			className="agent"
			data-state={state}
			data-level={level}
			data-harness={harnessKey(s.harness)}
			data-need={need || undefined}
			data-lead={data.lead ? "" : undefined}
			data-reports={data.reports ? "" : undefined}
			data-quiet={!s.queued || undefined}
			data-flag={data.flag || undefined}
			data-point={data.point || undefined}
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
			<h3 title={name}>{name}</h3>
			{data.reports ? (
				<b className="reports" title={`${data.reports} agent${data.reports === 1 ? "" : "s"} report${data.reports === 1 ? "s" : ""} to ${name}`}>
					<span aria-hidden="true">{data.reports > 99 ? "99+" : data.reports}</span>
					<span className="sr-only">{`${data.reports} agent${data.reports === 1 ? "" : "s"} report${data.reports === 1 ? "s" : ""} to ${name}`}</span>
				</b>
			) : null}
			{data.lead ? (
				<p className="under" title={`under ${data.lead}`}>
					under {data.lead}
				</p>
			) : null}
			<i className="link" title={level === "mailbox" ? "Mailbox only (agm list)" : "Connected (agm list)"} />
			<div className="screen">
				{level === "linked" ? (
					<p className="dim">
						<i className="led" />
						<span>no signal</span>
					</p>
				) : null}
				{level === "observed" ? (
					<>
						<p className="hero" title={age ? `${state} for ${waited(since)}` : undefined}>
							<i className="led" title={`${state} (agm list)`} />
							<span>{state === "unknown" ? "" : state}</span>
							{age}
							{/* Under a task the hero is the tool's only room, and it yields first. */}
							{second && tool ? (
								<span className="tool" title={toolsTitle}>
									· {tool}
								</span>
							) : null}
						</p>
						{second ? (
							<p className="task" data-amber={second.amber || undefined} title={second.title}>
								<span>{second.text}</span>
							</p>
						) : tool ? (
							// The whole second line: a queued count cannot cut the name.
							<p className="tools" title={toolsTitle}>
								<span>{tool}</span>
							</p>
						) : null}
						{used !== null ? (
							<i
								className="gauge"
								data-high={used >= 0.8 || undefined}
								style={{ width: `${Math.round(used * 100)}%` }}
								title={`Context ${ctx?.tokens} of ${ctx?.window} tokens (agm observe)`}
							/>
						) : null}
					</>
				) : null}
			</div>
			{/* React Flow needs one handle per side to place a cable; the jacks are drawn on the cable. */}
			<Handle type="source" position={Position.Right} id="out" className="jack" />
			<Handle type="target" position={Position.Left} id="in" className="jack" />
			{s.queued ? (
				<div className="queue" title={`${s.queued} in the inbox (agm inbox)`}>
					<b key={s.queued}>{s.queued}</b>
					<span>queued</span>
				</div>
			) : null}
			<Badge harness={s.harness} />
			<div className="engraving">
				<span className="engrave" title={`Harness: ${s.harness ?? "none"}`}>
					{harnessKey(s.harness) === "unknown" ? (s.harness ?? "") : harnessKey(s.harness)}
				</span>
				<span className="model" title={s.presence?.model ? `Model: ${s.presence.model} (agm observe)` : undefined}>
					{s.presence?.model ?? ""}
				</span>
			</div>
		</article>
	);
}
