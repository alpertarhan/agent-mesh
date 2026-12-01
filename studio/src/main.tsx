import { createRoot } from "react-dom/client";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Board } from "./board/Board";
import { Key } from "./board/Key";
import { Feed } from "./Feed";
import { IconClose, IconPause, IconPower, IconSearch } from "./icons";
import { Listbox } from "./Listbox";
import { Inspector } from "./Inspector";
import { toMs, waited, type View } from "./layout";
import { delivery, harnessOf, kind, needsYou, pruneFresh, readStringSet, secondLine, stateOf, thread, unanswered, type Kind, type Selection, type Snapshot, type Traffic } from "./model";
import { useStudio } from "./useStudio";
import "./style.css";

const NO_TRAFFIC: Traffic[] = [];
const KINDS = ["all", "ask", "reply", "send"] as const;
const VIEWS: View[] = ["team", "tree", "state", "harness"];
const NEWEST = (a: Traffic, b: Traffic) => Date.parse(b.at) - Date.parse(a.at) || (a.id < b.id ? 1 : -1);

function Mark() {
	return (
		<svg className="mark" viewBox="0 0 24 24" width="22" height="22" aria-hidden="true">
			<path d="M6.5 6.5 10 10M17.5 6.5 14 10M6.5 17.5 10 14M17.5 17.5 14 14" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
			<rect x="9" y="9" width="6" height="6" rx="1.6" fill="currentColor" />
			<rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1.2" fill="currentColor" />
			<rect x="17" y="2.5" width="4.5" height="4.5" rx="1.2" fill="currentColor" />
			<rect x="2.5" y="17" width="4.5" height="4.5" rx="1.2" fill="currentColor" />
			<rect x="17" y="17" width="4.5" height="4.5" rx="1.2" fill="currentColor" />
			<circle cx="8.1" cy="8.1" r="1.7" fill="var(--amber)" />
			<circle cx="15.9" cy="15.9" r="1.7" fill="var(--red)" />
		</svg>
	);
}

/** Rows that reached the screen since the last change stay marked for a moment. */
function useFresh(rows: string[] | undefined) {
	const [fresh, setFresh] = useState<Set<string>>(() => new Set());
	const known = useRef<Set<string> | null>(null);
	const timers = useRef<Set<number>>(new Set());
	useEffect(() => {
		if (!rows) return; // before the first snapshot: the first rows are history, not news
		if (!known.current) known.current = new Set(rows);
		else {
			pruneFresh(known.current, rows);
			const add = rows.filter((id) => !known.current!.has(id));
			if (!add.length) return;
			for (const id of add) known.current!.add(id);
			setFresh((s) => new Set([...s, ...add]));
			const id = window.setTimeout(() => { timers.current.delete(id); setFresh((s) => new Set([...s].filter((row) => !add.includes(row)))); }, 3000);
			timers.current.add(id);
		}
	}, [rows]);
	useEffect(() => () => { for (const id of timers.current) window.clearTimeout(id); timers.current.clear(); }, []);
	return fresh;
}

/** What waits at the pass: an agent that waits for someone, or one with asks nobody answered. */
function passItems(snapshot: Snapshot | null) {
	const asks = unanswered(snapshot?.traffic ?? NO_TRAFFIC);
	const now = Date.now();
	return (snapshot?.sessions ?? []).flatMap((s) => {
		const mine = asks.filter((t) => t.to === s.id);
		const waiting = needsYou(s) ? secondLine(s) : null;
		if (!waiting && !mine.length) return [];
		const reason = s.presence?.waiting_for?.trim();
		const why = waiting
			? stateOf(s) === "waiting" && reason
				? `is waiting for ${reason}`
				: waiting.text
			: `has ${mine.length} ask${mine.length === 1 ? "" : "s"} unanswered`;
		const since = waiting && s.state_since ? toMs(s.state_since) : mine.length ? Math.min(...mine.map((t) => toMs(t.at))) : 0;
		return [{ id: s.id, name: s.name || s.id, why, age: since ? waited(now - since) : "" }];
	});
}

/** A tab hidden for this long reports what arrived meanwhile when it is seen again. */
const AWAY_MIN_MS = 2 * 60_000;
type Away = { mins: number; messages: Traffic[]; started: string[] };

/** What happened while the tab was hidden: the rows that reached the tape, and the agents that came to need someone. */
function useAway(snapshot: Snapshot | null, need: Set<string>) {
	const [away, setAway] = useState<Away | null>(null);
	// The latest snapshot and pass, for the listeners that outlive a render.
	const latest = useRef({ snapshot, need });
	latest.current = { snapshot, need };
	const hidden = useRef<{ since: number; messages: Traffic[]; seen: Set<string>; before: Set<string> } | null>(null);
	useEffect(() => {
		const onToggle = () => {
			const h = hidden.current;
			if (document.hidden) {
				// What is on hand now is history, not news.
				if (!h)
					hidden.current = { since: Date.now(), messages: [], seen: new Set(latest.current.snapshot?.traffic.map((t) => t.id)), before: new Set(latest.current.need) };
				return;
			}
			hidden.current = null;
			if (!h) return;
			const mins = Math.floor((Date.now() - h.since) / 60_000);
			const started = [...latest.current.need].filter((id) => !h.before.has(id));
			if (mins * 60_000 >= AWAY_MIN_MS && (h.messages.length || started.length)) setAway({ mins, messages: [...h.messages].sort(NEWEST), started });
		};
		document.addEventListener("visibilitychange", onToggle);
		return () => document.removeEventListener("visibilitychange", onToggle);
	}, []);
	// Rows that reach the tape while the tab is hidden.
	useEffect(() => {
		const h = hidden.current;
		if (!h || !document.hidden) return;
		for (const t of latest.current.snapshot?.traffic ?? []) if (!h.seen.has(t.id) && (h.seen.add(t.id), true)) h.messages.push(t);
	}, [snapshot]);
	return [away, () => setAway(null)] as const;
}

function App() {
	const studio = useStudio();
	const { snapshot, live, status, error } = studio;
	const [query, setQuery] = useState("");
	const [filter, setFilter] = useState<"all" | Kind>("all");
	const [harness, setHarness] = useState("");
	const [selection, select] = useState<Selection>(null);
	const [tape, setTape] = useState<"collapsed" | "normal" | "tall">("normal");
	/** the tape shows only the messages between these two agents */
	const [pair, setPair] = useState<[string, string] | null>(null);

	// A followed thread stays in sight in the tape's header: who is talking, how much has been said, and the newest word.
	const [follow, setFollow] = useState<string | null>(null);
	const followed = useMemo(() => {
		if (!follow || !snapshot) return null;
		const rows = snapshot.traffic.filter((t) => thread(snapshot.traffic, follow).has(t.id)).sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
		const anchor = snapshot.traffic.find((t) => t.id === follow) ?? rows[0];
		return anchor && rows.length ? { rows, anchor } : null;
	}, [follow, snapshot]);
		// A thread outlives its anchor on the tape: the newest reply to it takes its place, until nothing is left.
		useEffect(() => {
			if (!follow || !snapshot || snapshot.traffic.some((t) => t.id === follow)) return;
			setFollow(snapshot.traffic.find((t) => t.reply_to === follow)?.id ?? null);
		}, [follow, snapshot]);
	const [needOnly, setNeedOnly] = useState(false);
	// How the shelves are arranged, and who stands pinned at the front, stay as they were left.
	const [view, setView] = useState<View>(() => (VIEWS as View[]).find((v) => v === localStorage.getItem("studio.view")) ?? "team");
	const [pinned, setPinned] = useState<Set<string>>(() => readStringSet(localStorage.getItem("studio.pinned")));
	const pin = useCallback((id: string, on: boolean) => {
		setPinned((old) => {
			const next = new Set(old);
			if (on) next.add(id);
			else next.delete(id);
			localStorage.setItem("studio.pinned", JSON.stringify([...next]));
			return next;
		});
	}, []);
	useEffect(() => localStorage.setItem("studio.view", view), [view]);
	// Ages on the nameplates and at the pass move with the clock, five seconds at a time.
	const [ageTick, tick] = useState(0);
	useEffect(() => {
		if (status !== "live" || studio.held) return;
		const id = window.setInterval(() => tick((x) => x + 1), 5000);
		return () => window.clearInterval(id);
	}, [status, studio.held]);
	useEffect(() => {
		// A narrow screen starts with the tape folded to its header.
		const narrow = matchMedia("(max-width: 900px)");
		const follow = () => setTape(narrow.matches ? "collapsed" : "normal");
		follow();
		narrow.addEventListener("change", follow);
		return () => narrow.removeEventListener("change", follow);
	}, []);
	const waiting = error.startsWith("Open the private");
	const ids = useMemo(() => snapshot?.traffic.map((t) => t.id), [snapshot]);
	const fresh = useFresh(ids);
	const names = useCallback((id: string) => snapshot?.sessions.find((s) => s.id === id)?.name || id, [snapshot]);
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
		const onScreen = new Set(snapshot.traffic.map((t) => t.id));
		return live.traffic.filter((t) => !onScreen.has(t.id)).length;
	}, [live, snapshot]);
	const awaiting = useMemo(() => unanswered(snapshot?.traffic ?? NO_TRAFFIC).length, [snapshot]);
	// The agents that need someone: an unanswered ask waits at them, their task is blocked, or they report that they
	// are waiting (for the user). A figure that is linked but reports nothing shows neither, so it counts for its asks only.
	const need = useMemo(() => {
		const known = new Set((snapshot?.sessions ?? []).map((s) => s.id));
		const out = new Set<string>();
		for (const t of unanswered(snapshot?.traffic ?? NO_TRAFFIC)) if (known.has(t.to)) out.add(t.to);
		for (const s of snapshot?.sessions ?? []) if (needsYou(s)) out.add(s.id);
		return out;
	}, [snapshot]);
	const [away, dismissAway] = useAway(snapshot, need);
	const pass = useMemo(() => passItems(snapshot), [snapshot, ageTick]);
	// The pass is one line. The chips past its end keep their place in the DOM, out of sight, so that they can be
	// counted again when the window changes; the rest sits behind a count until asked for.
	const passList = useRef<HTMLUListElement>(null);
	const [passFit, setPassFit] = useState(Infinity);
	const [passOpen, setPassOpen] = useState(false);
	const measurePass = useCallback(() => {
		const ul = passList.current;
		if (!ul) return;
		// 88px: the place of the count that ends the line.
		const room = ul.clientWidth - 88;
		let used = 0,
			n = 0;
		for (const chip of ul.querySelectorAll<HTMLButtonElement>("li > button:not(.more)")) {
			// A chip squeezed on the line still tells its whole width by its content.
			used += Math.max(chip.offsetWidth, chip.scrollWidth + 2) + 6;
			if (used > room) break;
			n++;
		}
		setPassFit(Math.max(1, n));
	}, []);
	useLayoutEffect(() => {
		measurePass();
		window.addEventListener("resize", measurePass);
		return () => window.removeEventListener("resize", measurePass);
	}, [pass, passOpen, measurePass]);
	// The tape row under the pointer or the keyboard: it lights both figures and its own note.
	const [pointedId, point] = useState<string | null>(null);
	const pointed = useMemo(() => snapshot?.traffic.find((t) => t.id === pointedId) ?? null, [snapshot, pointedId]);
	const needing = needOnly && need.size > 0;
	useEffect(() => {
		const off = (e: KeyboardEvent) => e.key === "Escape" && setNeedOnly(false);
		window.addEventListener("keydown", off);
		return () => window.removeEventListener("keydown", off);
	}, []);
	// A figure chosen from the search box or the pass comes into view.
	const selectedId = selection?.type === "agent" ? selection.id : null;
	useLayoutEffect(() => {
		if (selectedId) document.querySelector<HTMLElement>(`.slot[data-id="${CSS.escape(selectedId)}"] .figure`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
	}, [selectedId]);
	// Escape returns focus to the selected tape row, else to what had it before the tray opened.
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
				: `Live · ${plural(sessions.length, "agent")}`
			: status === "offline"
				? "Mesh offline"
				: status === "reconnecting"
					? "Reconnecting…"
					: "Connecting…";
	let note: ReactNode = null;
	let hint = "";
	if (waiting)
		note = (
			<div className="notice">
				<h1>This view is private.</h1>
				<p>{error}</p>
			</div>
		);
	else if (!snapshot)
		note = (
			<div className="notice">
				<h1>Connecting…</h1>
				<p>Reading the mesh from the Studio host.</p>
			</div>
		);
	else if (status === "offline")
		note = (
			<div className="notice">
				<h1>Mesh offline.</h1>
				<p>No mesh is running on this socket. Studio never starts one: run agm daemon, and the board returns.</p>
			</div>
		);
	else if (!sessions.length)
		note = (
			<div className="notice">
				<h1>No agents yet.</h1>
				<p>Agents appear here when they register with the daemon.</p>
			</div>
		);
	else if (!snapshot.traffic_supported) hint = "This daemon version has no message feed. Restart agm daemon from the current build to see traffic.";
	else if (!total) hint = "Notes fly with the first message.";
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
			<header className="bar">
				<span className="brand">
					<Mark />
					<b>agent-mesh</b>
					<span>Studio</span>
				</span>
				<label className="c search">
					<IconSearch />
					<input
						type="search"
						placeholder="Find an agent or a message"
						aria-label="Find an agent or a message"
						value={query}
						onChange={(e) => setQuery(e.target.value)}
						onKeyDown={(e) => {
							// Enter picks the best match by name: its figure is selected and brought into view.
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
				</label>
				<i className="sep" aria-hidden="true" />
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
							{k === "ask" && awaiting > 0 && <i className="ask-count">{awaiting}</i>}
						</button>
					))}
				</div>
				<Listbox
					label="Filter by harness"
					value={shown}
					onChange={setHarness}
					options={[{ value: "", label: <span>All harnesses</span> }, ...harnesses.map(([h, n]) => ({ value: h, count: n, label: <span>{h}</span> }))]}
				/>
				<i className="sep" aria-hidden="true" />
				<span className="status" data-status={status} data-held={studio.held || undefined} role="status">
					<i />
					<span>{statusText}</span>
				</span>
				<button
					type="button"
					className="c need"
					data-n={need.size || undefined}
					aria-pressed={needing}
					disabled={!need.size}
					title="Agents with an unanswered ask, a blocked task or a waiting state. Press to show only them; Escape clears."
					onClick={() => setNeedOnly((v) => !v)}
				>
					<i />
					{need.size} need{need.size === 1 ? "s" : ""} you
				</button>
				<Key />
				{tools && (
					<button type="button" className="c" aria-pressed={studio.held} onClick={studio.held ? studio.resume : studio.hold}>
						<IconPause />
						Freeze
					</button>
				)}
				<button type="button" className="c" onClick={() => void studio.close()}>
					<IconPower />
					Close Studio
				</button>
			</header>
			{away && !waiting && (
				<section className="away" aria-label="While you were away">
					<p className="away-text">
						<b>Away {away.mins}m</b>{" "}
							{away.messages.length ? `${away.messages.length} message${away.messages.length === 1 ? "" : "s"} arrived` : ""}
							{away.started.length ? `${away.messages.length ? " · " : ""}${away.started.length} agent${away.started.length === 1 ? "" : "s"} came to need you` : ""}
					</p>
					{away.started.slice(0, 3).map((id) => (
						<button key={id} type="button" className="c" onClick={() => select({ type: "agent", id })}>
							{names(id)}
						</button>
					))}
					{away.messages.length ? (
						<button type="button" className="c" onClick={() => select({ type: "message", id: away.messages[0]!.id })}>
							Newest message
						</button>
					) : null}
					<button type="button" className="icon-btn" aria-label="Dismiss" onClick={dismissAway}>
						<IconClose />
					</button>
				</section>
			)}

			{error && !waiting && (
				<p className="notice" role="alert">
					{error}
				</p>
			)}
			{!waiting && snapshot && status === "live" && (
				<section className="pass" data-wait={pass.length > 0 || undefined} data-open={passOpen || undefined} aria-label="The pass">
					<h2>The pass</h2>
					{pass.length ? (
						<ul ref={passList}>
							{pass.map((p, i) => (
								<li key={p.id} data-over={!passOpen && i >= passFit ? "" : undefined}>
									<button type="button" onClick={() => select({ type: "agent", id: p.id })} title="Open this agent">
										<b>{p.name}</b> {p.why}
										{p.age ? <> · <span className="age">{p.age}</span></> : null}
								</button>
							</li>
						))}
						{pass.length > passFit ? (
							<li>
								<button
									type="button"
									className="more"
									aria-expanded={passOpen}
									onClick={() => setPassOpen(!passOpen)}
								>
									{passOpen ? "Less" : `+${pass.length - passFit} more`}
								</button>
							</li>
						) : null}
						</ul>
					) : (
						<p className="clear">Nothing waits for you.</p>
					)}
					<div className="keys views" role="group" aria-label="Arrange the shelves by">
						{VIEWS.map((v) => (
							<button key={v} type="button" aria-pressed={view === v} onClick={() => setView(v)}>
								{v === "team" ? "Team" : v === "tree" ? "Tree" : v === "state" ? "State" : "Harness"}
							</button>
						))}
					</div>
				</section>
			)}
			<main className="stage">
				{!waiting && (
					<Board
						sessions={sessions}
						// Offline empties the air: no note is in flight when nobody is attached.
						live={live && status !== "offline" ? live.traffic : null}
						rows={live?.traffic ?? []}
						flowing={status === "live" && !studio.held}
						selection={selection}
						harness={shown}
						need={need}
						needOnly={needing}
						view={view}
						pinned={pinned}
						pointed={pointed}
						names={names}
						onSelect={select}
					/>
				)}
				{note}
				{hint && <p className="hint">{hint}</p>}
			</main>
			{selection && (
				<Inspector
					selection={selection}
					snapshot={snapshot ?? { sessions: [], traffic: [], traffic_supported: false }}
					names={names}
					pinned={pinned}
					onPin={pin}
					follow={follow}
					onFollow={setFollow}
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
				followed={followed ? { from: followed.anchor.from, to: followed.anchor.to, count: followed.rows.length, latest: followed.rows[followed.rows.length - 1]! } : null}
				onStopFollow={() => setFollow(null)}
				onPoint={point}
				onHeight={() => setTape((t) => (t === "collapsed" ? "normal" : t === "normal" ? "tall" : "collapsed"))}
				onPick={(id) => select({ type: "message", id })}
				state={(m) => delivery(snapshot?.traffic ?? NO_TRAFFIC, m)}
			/>
		</div>
	);
}

createRoot(document.getElementById("root")!).render(<App />);
