import { useEffect, useState } from "react";
import type { Snapshot } from "./model";

const fragment = location.hash.slice(1);
const issuedToken = new URLSearchParams(fragment).get("token") || fragment;
if (issuedToken) {
	sessionStorage.setItem("studio.token", issuedToken);
	history.replaceState(null, "", location.pathname);
}
const token = issuedToken || sessionStorage.getItem("studio.token");
const headers = { Authorization: "Bearer " + (token || "") };

export function useStudio() {
	const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
	const [updated, setUpdated] = useState<Date | null>(null);
	const [error, setError] = useState("");
	const [closed, setClosed] = useState(false);
	const [revision, retry] = useState(0);
	useEffect(() => {
		if (!token || closed) return;
		const controller = new AbortController();
		// This connection only keeps the UI host alive; it never binds a broker session.
		void fetch("/api/lease", { headers, signal: controller.signal })
			.then(async (response) => {
				if (!response.ok) return; // The snapshot request reports expired credentials.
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
		let disposed = false,
			timer: number | undefined,
			pending = false;
		const controller = new AbortController();
		async function poll() {
			window.clearTimeout(timer);
			if (disposed || document.hidden || pending) return;
			pending = true;
			try {
				const r = await fetch("/api/snapshot", {
					headers,
					signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
					cache: "no-store",
				});
				if (!r.ok)
					throw Error(
						r.status === 401 || r.status === 403
							? "Launch link expired. Run agm studio again."
							: r.status === 503
								? "Mesh offline. Waiting for an existing daemon."
								: "Studio connection unavailable.",
					);
				const value = (await r.json()) as Snapshot;
				if (!disposed) {
					setSnapshot({
						...value,
						sessions: value.sessions ?? [],
						traffic: value.traffic ?? [],
					});
					setUpdated(new Date());
					setError("");
				}
			} catch (e) {
				if (!disposed)
					setError(
						e instanceof TypeError
							? "Studio connection unavailable."
							: e instanceof Error
								? e.message
								: "Snapshot unavailable.",
					);
			} finally {
				pending = false;
				if (!disposed && !document.hidden)
					timer = window.setTimeout(poll, 2000);
			}
		}
		void poll();
		document.addEventListener("visibilitychange", poll);
		return () => {
			disposed = true;
			controller.abort();
			clearTimeout(timer);
			document.removeEventListener("visibilitychange", poll);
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
	return {
		snapshot,
		updated,
		error: token ? error : "Open the private link printed by agm studio.",
		closed,
		close,
		reconnect: () => retry((x) => x + 1),
	};
}
