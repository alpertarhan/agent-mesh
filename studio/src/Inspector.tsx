import { useEffect, useState, type ReactNode } from "react";
import { Arrow, IconClose } from "./icons";
import { leadOf, toMs, waited } from "./layout";
import {
	clock,
	kind,
	levelOf,
	shq,
	stateOf,
	thread,
	workOf,
	type Message,
	type Selection,
	type Snapshot,

} from "./model";

/** A retained row as the board, the cable or the thread holds it. */
type Row = {
	id: string;
	from: string;
	to: string;
	at: unknown;
	reply_to?: string | null;
	expects_reply?: boolean | null;
	preview?: string;
};

type Props = {
	selection: Exclude<Selection, null>;
	snapshot: Snapshot;
	names: (id: string) => string;
	/** the agents pinned to the crew at the front of the first shelf */
	pinned: Set<string>;
	onPin: (id: string, on: boolean) => void;
	/** the message whose thread is followed, if any */
	follow: string | null;
	onFollow: (id: string | null) => void;
	load: (id: string) => Promise<Message | null>;
	onPick: (id: string) => void;
	/** Filter the feed to the messages between two agents, in both directions. */
	onConversation: (a: string, b: string) => void;
	onClose: (byKey?: boolean) => void;
};

/** The commands that do the same from a terminal: one full-width row each, never split, each with its copy key. */
function Cli({ lines }: { lines: string[] }) {
	const [copied, setCopied] = useState<string | null>(null);
	const copy = (l: string) => () => {
		void navigator.clipboard.writeText(l).then(() => {
			setCopied(l);
			setTimeout(() => setCopied((c) => (c === l ? null : c)), 1500);
		});
	};
	return (
		<div className="cli">
			<span>CLI</span>
			{lines.map((l) => (
				<div className="cli-line" key={l}>
					<code tabIndex={0}>{l}</code>
					{navigator.clipboard && (
						<button type="button" className="copy" aria-label={`Copy: ${l}`} onClick={copy(l)}>
							{copied === l ? "Copied" : "Copy"}
						</button>
					)}
				</div>
			))}
		</div>
	);
}
function List({ title, rows, names, current, onPick }: { title: string; rows: Row[]; names: Props["names"]; current?: string; onPick: Props["onPick"] }) {
	return (
		<section className="insp-section">
			<h3>{title}</h3>
			{rows.length ? (
				<ol className="mini">
					{rows.map((m) => (
						<li key={m.id}>
							<button type="button" className="mini-row" aria-current={m.id === current || undefined} onClick={() => onPick(m.id)}>
								<time dateTime={String(m.at)}>{clock(String(m.at))}</time>
								<span className="route">
									{names(m.from)} <Arrow /> {names(m.to)}
									<span className="kind">
										<i className="dot" data-kind={kind(m)} />
										{kind(m)}
									</span>
								</span>
								<span className="preview">{m.preview || "No text"}</span>
							</button>
						</li>
					))}
				</ol>
			) : (
				<p className="insp-empty">Nothing retained.</p>
			)}
		</section>
	);
}

export function Inspector({ selection, snapshot, names, pinned, onPin, follow, onFollow, load, onPick, onConversation, onClose }: Props) {
	const traffic = snapshot.traffic;
	const pick = (id: string) => () => onPick(id);
	const [full, setFull] = useState<Message | null | undefined>(undefined);
	const id = selection.type === "message" ? selection.id : null;

	useEffect(() => {
		const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose(true);
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [onClose]);

	// The full text is fetched for the selected message only.
	useEffect(() => {
		if (!id) return;
		let live = true;
		setFull(undefined);
		void load(id).then((m) => live && setFull(m));
		return () => {
			live = false;
		};
	}, [id, load]);

	let body: ReactNode;
	if (selection.type === "message") {
		const row = traffic.find((t) => t.id === id);
		const m = full ?? row;
		const related = thread(traffic, selection.id);
		// Any message of a followed thread offers the way out of following it.
		const following = !!follow && !!traffic.some((t) => t.id === selection.id) && thread(traffic, follow).has(selection.id);
		// The work its taker linked to this ask, while the reply is still owed.
		const job = row?.expects_reply && !row.reply_to ? workOf(snapshot.sessions, row.id) : null;
		body = !m ? (
			<p className="insp-empty">This message is no longer retained. The daemon keeps the newest 200.</p>
		) : (
			<>
				<h2>
					<span className={`signal ${kind(m)}`}>{kind(m)}</span>
				</h2>
				<p className="insp-route">
					{names(m.from)} <Arrow /> {names(m.to)}
				</p>
				<p className="insp-when">Sent {clock(m.at)}</p>
				<p className="full">{full ? full.text : row?.preview}</p>
				{full === null && <p className="insp-empty">The full text could not be loaded.</p>}
				{row && (
					<dl className="facts">
						{!!full?.attachments && (<><dt>Attachments</dt><dd>{full.attachments}</dd></>)}
						<dt>Delivery</dt>
						<dd>{row.seen_at ? `Seen ${clock(row.seen_at)}` : "Not seen yet"}</dd>
						{row.expects_reply && !row.reply_to && <><dt>Reply</dt><dd>{traffic.some((t) => t.reply_to === row.id) ? "Received" : "Awaited"}</dd></>}
						{job && (
							<><dt>Task</dt><dd>
								{job.task.state}{job.task.waiting_for || job.task.summary ? " · " + (job.task.waiting_for || job.task.summary) : ""} <span className="dim">(agm task, {names(job.by)})</span>
							</dd></>
						)}
					</dl>
				)}
				{row && <Cli lines={[`agm show ${shq(row.id)}`, `agm track ${shq(row.id)}`, ...(row.expects_reply && !row.reply_to ? [`agm reply ${shq(row.id)} '<answer>'`, `agm wait -reply-to ${shq(row.id)}`] : [])]} />}
				<button type="button" className="act" onClick={() => onConversation(m.from, m.to)}>
					Show conversation
				</button>
				{row && (
					<button
						type="button"
						className="act second"
						aria-pressed={following}
						onClick={() => onFollow(following ? null : row.id)}
					>
						{following ? "Stop following this thread" : "Follow this thread"}
					</button>
				)}
				<List
					title={`${related.size} retained message${related.size === 1 ? "" : "s"} in this thread`}
					rows={traffic.filter((t) => related.has(t.id)).sort((a, b) => Date.parse(a.at) - Date.parse(b.at))} names={names} current={selection.id} onPick={onPick} />
			</>
		);
	} else if (selection.type === "agent") {
		const s = snapshot.sessions.find((x) => x.id === selection.id);
		const context = s?.presence?.context;
		const known = new Set(snapshot.sessions.map((x) => x.id));
		const reports = s ? snapshot.sessions.filter((x) => x.id !== s.id && leadOf(x, known) === s.id) : [];
		// A lead still in the snapshot can be picked; one that is gone says so.
		const who = (id: string) =>
			known.has(id) ? (
				<button type="button" className="link-btn" onClick={pick(id)}>{names(id)}</button>
			) : (
				<>{names(id)} <span className="dim">(left the mesh)</span></>
			);
		body = !s ? (
			<p className="insp-empty">This agent left the mesh.</p>
		) : (
			<>
				<h2>{s.name || s.id}</h2>
				<p className="insp-sub">{s.id} · {s.harness || "agent"}</p>
				<dl className="facts">
					<dt>State</dt>
					<dd>
						{stateOf(s) === "unknown" ? "no signal" : stateOf(s)}
						{levelOf(s) === "observed" && s.state_since ? <> · <time>{waited(Date.now() - toMs(s.state_since))}</time></> : null}
					</dd>
					{s.task?.state === "blocked" && (<><dt>Blocked</dt><dd>{s.task.waiting_for || s.task.summary || "no reason given"}</dd></>)}
					{s.presence?.waiting_for?.trim() && (<><dt>Waiting for</dt><dd>{s.presence.waiting_for}</dd></>)}
					<dt>Queue</dt>
					<dd>{s.queued} waiting</dd>
					{s.mail && s.mail !== "push" ? (<><dt>Mail</dt><dd>{s.mail === "inbox" ? "Read only when it runs agm inbox; nothing wakes it" : "Read at its next prompt; nothing wakes it when idle"} <span className="dim">(harness behaviour, agm inspect)</span></dd></>) : null}
					{s.role && (<><dt>Role</dt><dd>{s.role.name}{s.role.description ? ` · ${s.role.description}` : ""}</dd></>)}
					{s.task?.summary && (<><dt>Task</dt><dd>{s.task.summary}</dd></>)}
					{s.reports_to && (<><dt>Reports to</dt><dd>{who(s.reports_to)}</dd></>)}
					{s.parent && (<><dt>Spawned by</dt><dd>{who(s.parent)}</dd></>)}
					{reports.length ? (<><dt>Reports</dt><dd>{reports.map((r, i) => (<span key={r.id}>{i ? ", " : ""}{who(r.id)} <span className="dim">({stateOf(r) === "unknown" ? "no signal" : stateOf(r)})</span></span>))}</dd></>) : null}
					{s.presence?.model && (<><dt>Model</dt><dd>{s.presence.model}</dd></>)}
					{context?.window ? (<><dt>Context</dt><dd>{Math.round((context.tokens / context.window) * 100)}% of {context.window.toLocaleString()}</dd></>) : null}
				</dl>
				<Cli lines={[`agm inspect ${shq(s.id)}`, `agm send ${shq(s.id)} '<message>'`]} />
				<button type="button" className="act second" aria-pressed={pinned.has(s.id)} onClick={() => onPin(s.id, !pinned.has(s.id))}>
					{pinned.has(s.id) ? "Unpin from the front shelf" : "Pin to the front shelf"}
				</button>
				<List title={`Messages involving ${s.name || s.id}`} rows={traffic.filter((t) => t.from === s.id || t.to === s.id).slice(0, 12)} names={names} onPick={onPick} />
			</>
		);
	}
	const key = JSON.stringify(selection);
	return (
		<aside className="inspector" aria-label="Details">
			<div className="insp-head">
				<button type="button" className="icon-btn" aria-label="Close details" onClick={() => onClose()}>
					<IconClose />
				</button>
			</div>
			<div className="insp-body" key={key}>
				{body}
			</div>
		</aside>
	);
}
