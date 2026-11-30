import { useCallback, useEffect, useRef, useState } from "react";
import type { Message, Session, Snapshot, Traffic } from "./model";

const fragment = location.hash.slice(1);
const issuedToken = new URLSearchParams(fragment).get("token") || fragment;
if (issuedToken) {
	sessionStorage.setItem("studio.token", issuedToken);
	history.replaceState(null, "", location.pathname);
}
const token = issuedToken || sessionStorage.getItem("studio.token");
const headers = { Authorization: "Bearer " + (token || "") };
const empty: Snapshot = { sessions: [], traffic: [], traffic_supported: false };
export type Status = "connecting" | "live" | "reconnecting" | "offline";
type Event = {
	daemon?: boolean;
	sessions?: Session[];
	traffic?: Traffic[];
	traffic_supported?: boolean;
};

/** A pulse takes this long to reach its receiver; the feed waits for it to dock. */
const TRAVEL_MS = 1400;
const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

export function useStudio() {
	/** newest, undelayed: pulses leave from here */
	const [live, setLive] = useState<Snapshot | null>(null);
	/** what is on screen */
	const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
	const [status, setStatus] = useState<Status>("connecting");
	const [held, setHeld] = useState(false);
	const [error, setError] = useState("");
	const [closed, setClosed] = useState(false);
	const [revision, retry] = useState(0);
	const hold = useRef(held);
	hold.current = held;
	const flushRef = useRef<() => void>(() => {});

	useEffect(() => {
		if (!token || closed) return;
		const controller = new AbortController();
		// This connection only keeps the UI host alive; it never binds a broker session.
		void fetch("/api/lease", { headers, signal: controller.signal })
			.then(async (response) => {
				if (!response.ok) return; // The event stream reports expired credentials.
				const reader = response.body?.getReader();
				if (!reader) throw Error();
				while (!(await reader.read()).done) {
					/* discard lease keepalives */
				}
				if (!controller.signal.aborted)
					setError("Studio connection ended. Reconnect or run agm studio.");
			})
			.catch(() => {
				if (!controller.signal.aborted)
					setError("Cannot reach the Studio process.");
			});
		return () => controller.abort();
	}, [closed, revision]);

	useEffect(() => {
		if (!token || closed) return;
		const controller = new AbortController();
		// Every event keeps its own delay: its pulse docks TRAVEL_MS after it arrived, and the feed shows it then, not when
		// an earlier event's timer happens to fire. A snapshot older than the one on screen is never shown.
		let pending = { snap: empty, status: "offline" as Status, seq: 0 };
		let seq = 0;
		let shown = 0;
		const timers = new Set<number>();
		let backoff = 1000;
		let retryTimer: number | undefined;
		let history = true; // the first snapshot is retained history, not live traffic
		const show = (p: typeof pending) => {
			if (hold.current || p.seq <= shown) return;
			shown = p.seq;
			setSnapshot(p.snap);
			setStatus(p.status);
		};
		const flush = () => show(pending);
		flushRef.current = flush;
		const apply = (snap: Snapshot, status: Status) => {
			const mine = (pending = { snap, status, seq: ++seq });
			// A live change lands on screen once the pulse it spawns has docked.
			// (a few frames over: the pulse starts a render after its event, and the row must not beat its dock)
			const wait = status === "live" && !history && !calm() ? TRAVEL_MS + 50 : 0;
			if (!wait) return flush();
			const id = window.setTimeout(() => (timers.delete(id), show(mine)), wait);
			timers.add(id);
		};
		async function listen() {
			let primed = false;
			try {
				const r = await fetch("/api/events", {
					headers,
					signal: controller.signal,
					cache: "no-store",
				});
				if (r.status === 401 || r.status === 403)
					throw Error("Launch link expired. Run agm studio again.");
				if (!r.ok) throw Error("Studio connection unavailable.");
				setStatus((s) => (primed ? s : "connecting"));
				const reader = r.body?.getReader();
				if (!reader) throw Error();
				const decoder = new TextDecoder();
				let buffer = "";
				for (;;) {
					const { value, done } = await reader.read();
					if (done) break;
					buffer += decoder.decode(value, { stream: true });
					for (let cut = buffer.indexOf("\n\n"); cut >= 0; cut = buffer.indexOf("\n\n")) {
						const frame = buffer.slice(0, cut);
						buffer = buffer.slice(cut + 2);
						const data = frame
							.split("\n")
							.filter((line) => line.startsWith("data:"))
							.map((line) => line.slice(5).trim())
							.join("");
						if (!data) continue;
						let event: Event;
						try {
							event = JSON.parse(data) as Event;
						} catch {
							continue;
						}
						if (event.daemon && (!Array.isArray(event.sessions) || (event.traffic != null && !Array.isArray(event.traffic)))) continue;
						primed = true;
						backoff = 1000;
						history = false;
						if (event.daemon) {
							const snap: Snapshot = {
								sessions: event.sessions ?? [],
								traffic: event.traffic ?? [],
								traffic_supported: !!event.traffic_supported,
							};
							setLive(snap);
							apply(snap, "live");
						} else apply(empty, "offline");
					}
				}
				throw Error("Studio connection ended. Reconnecting.");
			} catch (e) {
				if (controller.signal.aborted) return;
				const fatal = e instanceof Error && e.message.includes("expired");
				if (fatal) {
					setError(e instanceof Error ? e.message : "Studio connection unavailable.");
					return;
				}
				setError("");
			}
			setStatus("reconnecting");
			retryTimer = window.setTimeout(listen, backoff);
			backoff = Math.min(backoff * 2, 5000);
		}
		void listen();
		return () => {
			controller.abort();
			clearTimeout(retryTimer);
			for (const id of timers) clearTimeout(id);
		};
	}, [closed, revision]);

	async function close() {
		try {
			const r = await fetch("/api/close", { method: "POST", headers });
			if (!r.ok) throw Error();
			setClosed(true);
			sessionStorage.removeItem("studio.token");
		} catch {
			setError("Could not close Studio. Use Ctrl+C in its terminal.");
		}
	}

	/** The full text of one retained message, or null when it is gone. */
	const message = useCallback(async (id: string): Promise<Message | null> => {
		try {
			const r = await fetch("/api/message?id=" + encodeURIComponent(id), {
				headers,
				signal: AbortSignal.timeout(10000),
				cache: "no-store",
			});
			return r.ok ? ((await r.json()) as Message) : null;
		} catch {
			return null;
		}
	}, []);

	return {
		snapshot,
		live,
		status,
		held,
		hold: () => setHeld(true),
		resume: () => {
			hold.current = false;
			setHeld(false);
			flushRef.current();
		},
		message,
		error: token ? error : "Open the private link printed by agm studio.",
		closed,
		close,
		reconnect: () => retry((x) => x + 1),
	};
}
