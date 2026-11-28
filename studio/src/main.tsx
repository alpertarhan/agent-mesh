import { ReactFlowProvider } from "@xyflow/react";
import { createRoot } from "react-dom/client";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { MeshBoard } from "./board/MeshBoard";
import { Feed } from "./Feed";
import { Badge } from "./board/Badges";
import { IconPause, IconPower } from "./icons";
import { Listbox } from "./Listbox";
import { Inspector } from "./Inspector";
import { cables, type Cable } from "./layout";
import { delivery, harnessOf, kind, needsYou, unanswered, type Kind, type Selection, type Snapshot, type Traffic } from "./model";
import { useStudio } from "./useStudio";
import "./style.css";

const NO_TRAFFIC: Traffic[] = [];
const NO_LINKS: Cable[] = [];
const KINDS = ["all", "ask", "reply", "send"] as const;
const NEWEST = (a: Traffic, b: Traffic) => Date.parse(b.at) - Date.parse(a.at) || (a.id < b.id ? 1 : -1);

function Mark() {
	return (
		<svg className="mark" viewBox="0 0 24 24" width="26" height="26" aria-hidden="true">
			<path d="M6.5 6.5 10 10M17.5 6.5 14 10M6.5 17.5 10 14M17.5 17.5 14 14" fill="none" stroke="#6f8ea1" strokeWidth="1.8" strokeLinecap="round" />
			<rect x="9" y="9" width="6" height="6" rx="1.6" fill="#d6dddf" />
			<rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1.2" fill="#d6dddf" />
			<rect x="17" y="2.5" width="4.5" height="4.5" rx="1.2" fill="#d6dddf" />
			<rect x="2.5" y="17" width="4.5" height="4.5" rx="1.2" fill="#d6dddf" />
			<rect x="17" y="17" width="4.5" height="4.5" rx="1.2" fill="#d6dddf" />
			<circle cx="8.1" cy="8.1" r="1.7" fill="#ffb020" />
			<circle cx="15.9" cy="15.9" r="1.7" fill="#4fdcec" />
		</svg>
	);
}

/** Rows that reached the screen since the last change stay lit for a moment. */
function useFresh(rows: string[] | undefined) {
	const [fresh, setFresh] = useState<Set<string>>(() => new Set());
	const known = useRef<Set<string> | null>(null);
	useEffect(() => {
		if (!rows) return; // before the first snapshot: the first rows are history, not news
		if (!known.current) known.current = new Set(rows);
		else {
			const add = rows.filter((id) => !known.current!.has(id));
			if (!add.length) return;
			for (const id of add) known.current!.add(id);
			setFresh((s) => new Set([...s, ...add]));
			setTimeout(() => setFresh((s) => new Set([...s].filter((id) => !add.includes(id)))), 3000);
		}
	}, [rows]);
	return fresh;
}

function Board(props: ComponentProps<typeof MeshBoard>) {
	return (
		<ReactFlowProvider>
			<MeshBoard {...props} />
		</ReactFlowProvider>
	);
}

function App() {
	const studio = useStudio();
	const { snapshot, live, status, error } = studio;
	const [query, setQuery] = useState("");
	const [filter, setFilter] = useState<"all" | Kind>("all");
	const [harness, setHarness] = useState("");
	const [selection, select] = useState<Selection>(null);
	const [tape, setTape] = useState<"collapsed" | "normal" | "tall">("normal");
	/** the feed shows only the messages between these two agents */
	const [pair, setPair] = useState<[string, string] | null>(null);
	const [needOnly, setNeedOnly] = useState(false);
	useEffect(() => {
		// A narrow screen starts with the tape folded to its header.
		const narrow = matchMedia("(max-width: 900px)");
		const follow = () => setTape(narrow.matches ? "collapsed" : "normal");
		follow();
		narrow.addEventListener("change", follow);
		return () => narrow.removeEventListener("change", follow);
	}, []);
	const waiting = error.startsWith("Open the private");
	const inflow = useMemo(() => live?.traffic ?? null, [live]);
	const links = useMemo(
		() => (snapshot ? cables(snapshot.traffic, new Set(snapshot.sessions.map((s) => s.id))) : NO_LINKS),
		[snapshot],
	);
	const ids = useMemo(() => snapshot?.traffic.map((t) => t.id), [snapshot]);
	const fresh = useFresh(ids);
	const names = useCallback(
		(id: string) => snapshot?.sessions.find((s) => s.id === id)?.name || id,
		[snapshot],
	);
	const harnesses = useMemo(() => {
		const n = new Map<string, number>();
		for (const s of snapshot?.sessions ?? []) n.set(harnessOf(s), (n.get(harnessOf(s)) ?? 0) + 1);
		return [...n].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1));
	}, [snapshot]);
	// A harness that has left the mesh no longer dims anyone.
	const shown = harnesses.some(([h]) => h === harness) ? harness : "";
	const q = query.trim().toLowerCase();
	const harnessById = useMemo(() => new Map((snapshot?.sessions ?? []).map((s) => [s.id, harnessOf(s)] as const)), [snapshot]);
	const rows = useMemo(
		() =>
			[...(snapshot?.traffic ?? [])]
				.sort(NEWEST)
				.filter(
					(m) =>
						(filter === "all" || kind(m) === filter) &&
						(!pair || (m.from === pair[0] && m.to === pair[1]) || (m.from === pair[1] && m.to === pair[0])) &&
						(!shown || harnessById.get(m.from) === shown || harnessById.get(m.to) === shown) &&
						(!q ||
							!!m.preview?.toLowerCase().includes(q) ||
							names(m.from).toLowerCase().includes(q) ||
							names(m.to).toLowerCase().includes(q)),
				),
		[snapshot, filter, q, names, pair, shown, harnessById],
	);
		const unseen = useMemo(() => {
		if (!live || !snapshot) return 0;
		const shown = new Set(snapshot.traffic.map((t) => t.id));
		return live.traffic.filter((t) => !shown.has(t.id)).length;
	}, [live, snapshot]);
	const awaiting = useMemo(() => unanswered(snapshot?.traffic ?? NO_TRAFFIC).length, [snapshot]);
	// The agents that need someone: an unanswered ask waits at them, their task is blocked, or they report that they
	// are waiting (for the user). A housing that is linked but reports nothing shows neither, so it counts for its asks only.
	const need = useMemo(() => {
		const known = new Set((snapshot?.sessions ?? []).map((s) => s.id));
		const out = new Set<string>();
		for (const t of unanswered(snapshot?.traffic ?? NO_TRAFFIC)) if (known.has(t.to)) out.add(t.to);
		for (const s of snapshot?.sessions ?? []) if (needsYou(s)) out.add(s.id);
		return out;
	}, [snapshot]);
	// The feed row under the pointer or the keyboard: its message lights its cable and both housings on the board.
	const [pointedId, point] = useState<string | null>(null);
	const pointed = useMemo(() => snapshot?.traffic.find((t) => t.id === pointedId) ?? null, [snapshot, pointedId]);
	const needing = needOnly && need.size > 0;
	useEffect(() => {
		const off = (e: KeyboardEvent) => e.key === "Escape" && setNeedOnly(false);
		window.addEventListener("keydown", off);
		return () => window.removeEventListener("keydown", off);
	}, []);
		// Escape returns focus to the selected feed row, else to what had it before the inspector opened.
	const opener = useRef<Element | null>(null);
	const open = !!selection;
	useLayoutEffect(() => {
		if (open) opener.current ??= document.activeElement;
		else opener.current = null;
	}, [open]);
	const closeDetails = useCallback((byKey?: boolean) => {
		if (byKey) {
			const back = document.querySelector<HTMLElement>('.row[aria-pressed="true"]') ?? opener.current;
			if (back instanceof HTMLElement && back.isConnected) back.focus();
		}
		select(null);
	}, []);

	if (studio.closed)
		return (
			<main className="closed">
				<h1>Studio closed.</h1>
				<p>Agents keep running. Run agm studio to watch again.</p>
			</main>
		);

	const sessions = snapshot?.sessions ?? [];
	const total = snapshot?.traffic.length ?? 0;
	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? "" : "s"}`;
	const statusText = waiting
		? "Waiting for the launch link"
		: status === "live"
			? studio.held
				? `Frozen · ${unseen} new since`
				: `Live · ${plural(sessions.length, "agent")} · ${plural(total, "message")}`
			: status === "offline"
				? "Mesh offline"
				: status === "reconnecting"
					? "Reconnecting…"
					: "Connecting…";
		let note: ReactNode = null;
	let hint = "";
	if (waiting)
		note = (
			<div className="note">
				<h1>This view is private.</h1>
				<p>{error}</p>
			</div>
		);
	else if (!snapshot)
		note = (
			<div className="note">
				<h1>Connecting…</h1>
				<p>Reading the mesh from the Studio host.</p>
			</div>
		);
	else if (status === "offline")
		note = (
			<div className="note">
				<h1>Mesh offline.</h1>
				<p>No mesh is running on this socket. Studio never starts one: run agm daemon, and the board returns.</p>
			</div>
		);
	else if (!sessions.length)
		note = (
			<div className="note">
				<h1>No agents yet.</h1>
				<p>Agents appear here when they register with the daemon.</p>
			</div>
		);
	else if (!snapshot.traffic_supported)
		hint = "This daemon version has no message feed. Restart agm daemon from the current build to see traffic.";
	else if (!links.length) hint = "Cables appear with the first message.";
	const empty =
		status === "offline"
			? "No mesh is running on this socket. Start one with: agm daemon"
			: !sessions.length
				? "No agents yet."
				: !total
					? snapshot?.traffic_supported
						? "No messages yet. The first one lands here the moment the broker accepts it."
						: "Messages need a daemon from the current build."
					: "No message matches.";

	const tools = status === "live" && sessions.length > 0;
	return (
		<div className="app" data-tape={tape}>
			<a
				className="skip"
				href="#messages"
				onClick={(e) => {
					e.preventDefault();
					(document.querySelector<HTMLElement>('.row[tabindex="0"]') ?? document.querySelector<HTMLElement>(".feed-toggle"))?.focus();
				}}
			>
				Skip to messages
			</a>
			<main className="stage">
				<div className="board-wrap">
					{!waiting && (
						<Board
							snapshot={snapshot}
							inflow={inflow}
							links={links}
							flowing={status === "live" && !studio.held}
							selection={selection}
							query={q}
							filter={filter}
							harness={shown}
							need={need}
							needOnly={needing}
							pointed={pointed}
							tape={tape}
							onSelect={select}
						/>
					)}
					{note}
					{hint && <p className="hint">{hint}</p>}
				</div>
			</main>
			<header className="rail">
				<span className="brand">
					<Mark />
					<b>agent-mesh</b>
					<span>Studio</span>
				</span>
				<input
					type="search"
					className="search"
					placeholder="Find an agent or a message"
					aria-label="Find an agent or a message"
					value={query}
					onChange={(e) => setQuery(e.target.value)}
					onKeyDown={(e) => {
						// Enter picks the best match by name: the housing is selected and the board brings it into view.
						if (e.key !== "Enter" || !q) return;
						const hit = sessions
							.filter((s) => (s.name ?? s.id).toLowerCase().includes(q) || s.id.toLowerCase().includes(q))
							.sort((a, b) => {
								const rank = (s: (typeof sessions)[number]) => ((s.name ?? s.id).toLowerCase() === q ? 0 : (s.name ?? s.id).toLowerCase().startsWith(q) ? 1 : 2);
								return rank(a) - rank(b) || (a.name ?? a.id).localeCompare(b.name ?? b.id);
							})[0];
						if (hit) select({ type: "agent", id: hit.id });
					}}
				/>
				<div className="keys" role="group" aria-label="Message kind">
					{KINDS.map((k) => (
						<button
							key={k}
							type="button"
							aria-pressed={filter === k}
							aria-label={k === "ask" && awaiting ? `Asks, ${awaiting} awaiting reply` : undefined}
							onClick={() => setFilter(k)}
						>
							{k === "all" ? "All" : k === "ask" ? "Asks" : k === "reply" ? "Replies" : "Sends"}
							{k === "ask" && awaiting > 0 && <span className="ask-count">{awaiting}</span>}
						</button>
					))}
				</div>
				<Listbox
					label="Filter by harness"
					value={shown}
					onChange={setHarness}
					options={[
						{ value: "", label: <span>All harnesses</span> },
						...harnesses.map(([h, n]) => ({
							value: h,
							count: n,
							label: (
								<>
									<Badge harness={h === "unknown" ? undefined : h} />
									<span>{h}</span>
								</>
							),
						})),
					]}
				/>
				<span className="status" data-status={status} data-held={studio.held || undefined} role="status">
					<i />
					<span>{statusText}</span>
				</span>
				<button
					type="button"
					className="need"
					data-n={need.size || undefined}
					aria-pressed={needing}
					disabled={!need.size}
					title="Agents with an unanswered ask, a blocked task or a waiting state. Press to show only them; Escape clears."
					onClick={() => setNeedOnly((v) => !v)}
				>
					<i />
					{need.size} need you
				</button>
				{tools && (
					<button type="button" className="btn" aria-pressed={studio.held} onClick={studio.held ? studio.resume : studio.hold}>
						<IconPause />
						Freeze
					</button>
				)}
				<button type="button" className="btn" onClick={() => void studio.close()}>
					<IconPower />
					Close Studio
				</button>
			</header>
			{error && !waiting && (
				<p className="notice" role="alert">
					{error}
				</p>
			)}
			{selection && (
				<Inspector
					selection={selection}
					snapshot={snapshot ?? { sessions: [], traffic: [], traffic_supported: false }}
					links={links}
					names={names}
					load={studio.message}
					onPick={(id) => select({ type: "message", id })}
					onConversation={(a, b) => setPair([a, b])}
					onClose={closeDetails}
				/>
			)}
			<Feed
				rows={rows}
				total={total}
				names={names}
				selected={selection?.type === "message" ? selection.id : null}
				fresh={fresh}
				height={tape}
				empty={empty}
				pair={pair ? `${names(pair[0])} and ${names(pair[1])}` : null}
				onClearPair={() => setPair(null)}
				onPoint={point}
				onHeight={() => setTape((t) => (t === "collapsed" ? "normal" : t === "normal" ? "tall" : "collapsed"))}
				onPick={(id) => select({ type: "message", id })}
				state={(m) => delivery(snapshot?.traffic ?? NO_TRAFFIC, m)}
			/>
		</div>
	);
}

createRoot(document.getElementById("root")!).render(<App />);
