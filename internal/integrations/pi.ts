// @ts-nocheck — one file for pi and omp; node builtins plus the host's own TUI package
// (loaded lazily, optional), no harness type imports.

import { spawn } from "node:child_process";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { stripVTControlCharacters } from "node:util";

const HARNESS = "__MESH_HARNESS__";
const MESH = process.env.AGM_BIN || "__MESH_BIN__";
// Canonical agent-facing wording (internal/integrations/text.go), injected by `agm install`.
const TEXT = /*__MESH_TEXT__*/ null;
/*__MESH_CONTEXT__*/
const BATCH_MAX = TEXT.batchMax; // UTF-8 bytes, including separators and deferred-mail notice
const MAX_FRAME = 1 << 20; // daemon protocol line limit (bytes)
const STATUS = "agent-mesh";
const TYPE = "agent_mesh";
const MESSAGE_PARAMETERS = {
	type: "object", additionalProperties: false, required: ["action", "summary"],
	properties: {
		action: { type: "string", enum: ["send", "ask", "reply"] },
		to: { type: "string", minLength: 1, maxLength: 256, description: "Recipient name or session ID for send/ask; omit for reply." },
		reply_to: { type: "string", minLength: 1, maxLength: 256, description: "Original message ID for reply; omit for send/ask." },
		summary: { type: "string", minLength: 1, description: "Readable message. No fixed character cap; the broker's serialized frame limit applies. Preserve technical names verbatim. For an oversized body, write it to a file and use the CLI with -ref (the native tool never truncates or splits the original)." },
		details: { type: "string", description: "Optional long-form details or code, preserved verbatim. No fixed character cap; the broker's serialized frame limit applies. For an oversized body, write it to a file and use the CLI with -ref." },
		files: { type: "array", maxItems: 16, items: { type: "string", minLength: 1, maxLength: 4096 }, description: "Paths mentioned verbatim in the message, not attachments. No files are read; use CLI -ref for file references." },
		constraints: { type: "array", maxItems: 8, items: { type: "string", minLength: 1, maxLength: 1000 }, description: "Boundaries the recipient must preserve, in readable sentences." },
	},
};

// Keep direct tool calls as bounded as host-validated calls; hosts may normalize arguments first.
function validateMessageParameters(params: any) {
	if (!params || typeof params !== "object" || Array.isArray(params)) throw new Error("message parameters must be an object");
	for (const key of MESSAGE_PARAMETERS.required) {
		if (!Object.hasOwn(params, key)) throw new Error(`${key} is required`);
	}
	const stringField = (value: any, spec: any, name: string) => {
		if (typeof value !== "string") throw new Error(`${name} must be a string`);
		// Cap code-point counting for bounded fields, and stop after the required
		// minimum for unbounded text. Never materialize an array over the input.
		const cap = spec.maxLength !== undefined ? spec.maxLength : spec.minLength ?? 0;
		let length = 0;
		for (const _ of value) {
			length++;
			if (length > cap) break;
		}
		if (length < (spec.minLength ?? 0)) throw new Error(`${name} must not be empty`);
		if (spec.maxLength !== undefined && length > spec.maxLength) throw new Error(`${name} exceeds ${spec.maxLength} characters`);
		if (spec.enum && !spec.enum.includes(value)) throw new Error(`${name} must be ${spec.enum.join(", ")}`);
	};
	for (const [key, value] of Object.entries(params)) {
		if (!Object.hasOwn(MESSAGE_PARAMETERS.properties, key)) throw new Error(`unknown message field: ${key}`);
		const spec = MESSAGE_PARAMETERS.properties[key];
		if (spec.type === "array") {
			if (!Array.isArray(value) || value.length > spec.maxItems) throw new Error(`${key} must be an array of at most ${spec.maxItems} strings`);
			for (const item of value) stringField(item, spec.items, key);
		} else stringField(value, spec, key);
	}
}

// clip cuts by code points (never splits a surrogate pair).
const cps = (s: string) => Array.from(String(s ?? ""));
const clip = (s: string, n: number) => {
	const a = cps(s);
	return a.length > n ? a.slice(0, n).join("") + "… (truncated)" : String(s ?? "");
};
// safe: peer text for the terminal. Escape sequences (e.g. OSC 52 clipboard writes) and
// other C0/C1 controls are removed; newlines and tabs stay. Model text is not changed.
const safe = (s: any) =>
	stripVTControlCharacters(String(s ?? "")).replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u202A-\u202E\u2066-\u2069]/g, "");
const fromOf = (m: any) => (m.from_name ? `${m.from_name} (${m.from})` : m.from);

// Model-facing text of one message (unchanged wording plus file references).
function modelText(m: any, native = false) {
	const kind = m.expects_reply ? "question" : m.reply_to ? `reply to ${m.reply_to}` : "message";
	const [blocks, refs] = meshBlocks(m, m.attachments ?? []);
	const hint = m.expects_reply ? `\n\n${fill(native ? TEXT.nativeReply : TEXT.reply, { cli: MESH, msg: m.id })}` : "";
	return meshContext(
		`**agent-mesh ${kind} from ${fromOf(m)}** [${m.id}]\n\n${TEXT.frame}\n\n`,
		blocks, refs + hint, `\n\n${fill(TEXT.fullText, { cli: MESH, msg: m.id })}`,
	);
}

// One completed request, never an entire agent turn (which includes tool/user waits).
function requestMetrics(m: any, firstDeltaAt: number | undefined) {
	const duration = m.durationMs ?? m.duration;
	if (!Number.isFinite(duration) || duration <= 0 || !Number.isSafeInteger(m.usage?.output) || m.usage.output < 0) return null;
	let ttft = m.ttft;
	let source = "native";
	if (!Number.isFinite(ttft)) {
		ttft = firstDeltaAt !== undefined && Number.isFinite(m.timestamp) ? firstDeltaAt - m.timestamp : undefined;
		source = "observed";
	}
	if (!Number.isFinite(ttft) || ttft < 0 || ttft > duration) {
		ttft = null;
		source = "unknown";
	}
	return {
		provider: m.provider, model: m.responseModel || m.model, model_source: m.responseModel ? "response" : "request", output_tokens: m.usage.output,
		duration_ms: duration, ttft_ms: ttft, ttft_source: source, observed_at: new Date().toISOString(),
	};
}

export default function agentMesh(pi) {
	let sessionId: string | undefined;
	let ctx: any;
	let nativeRegistered = false;
	let sock: net.Socket | undefined;
	let retry: ReturnType<typeof setTimeout> | undefined;
	let backoff = 250;
	let reqId = 0;
	let started = false; // daemon spawn attempted
	let sentName: string | undefined;
	let myName: string | undefined;
	let nameSyncing = false;
	let stopNameWatch: (() => void) | undefined;
	let state = "off"; // connecting | connected | reconnecting | unavailable | off
	let reason = "";
	let everConnected = false;
	let failures = 0;
	const replies = new Map<number, { resolve: Function; reject: Function; timer: ReturnType<typeof setTimeout> }>();
	const deferred = new Map<string, any>(); // id → message over the batch budget or dropped from the steer queue, not acked
	const inflight = new Map<string, { m: any; bytes: number }>(); // waiting for host persistence
	let deliveryBytes = 0; // charged across immediate and deferred deliveries in this run
	const compacting = new Set<string>(); // held by an optional compaction coordinator, not acked
	let deliveryGeneration = 0;
	const handed = new Set<string>(); // ids whose card reached message_end
	const recent: string[] = []; // acked ids: skip replays racing the ack
	const lateAcks = new Set<string>(); // persisted while disconnected: ack on reconnect
	let promptDepth = 0;
	const activeTools = new Map<string, string>(); // names only; no arguments or outputs
	let metrics: any = null;
	let responseStarted: number | undefined;
	let firstDeltaAt: number | undefined;
	let observationState = "off";
	let observationTimer: ReturnType<typeof setTimeout> | undefined;
	let heartbeat: ReturnType<typeof setInterval> | undefined;
	let observing = false;
	let observationDirty = false;
	let progressPending = false;
	let lastObservation = 0;

	// Mesh name: harness session name (/name), else $AGM_NAME, else the broker
	// generates a stable one from the session id (swift-otter).
	const sessionName = () => {
		try {
			return pi.getSessionName?.() || process.env.AGM_NAME || undefined;
		} catch {
			return undefined;
		}
	};

	const status = () => {
		if (!ctx?.hasUI) return;
		// Cozy footer: a state dot (shape + color, never color alone), the session name in
		// accent. Dynamic pieces are sanitized before styling —
		// safe() would strip the theme's own escapes.
		const th = ctx?.ui?.theme;
		const fg = (c: string, s: string) => (th?.fg ? th.fg(c, s) : s);
		let t = "";
		if (state === "connecting") t = fg("warning", "◐") + fg("dim", " mesh · connecting…");
		else if (state === "connected")
			t =
				fg("success", "●") +
				(myName
					? fg("dim", " mesh · ") + fg("accent", th?.bold ? th.bold(safe(myName)) : safe(myName))
					: fg("dim", " mesh · connected"));
		else if (state === "reconnecting") t = fg("warning", "◌") + fg("dim", " mesh · reconnecting…");
		else if (state === "unavailable") t = fg("error", "○") + fg("dim", ` mesh · unavailable${reason ? ` (${safe(reason)})` : ""}`);
		if (t && deferred.size) t += fg("dim", ` · ${deferred.size} waiting`);
		try {
			ctx.ui.setStatus?.(STATUS, t || undefined);
		} catch {}
	};
	const setState = (s: string, why = "") => {
		state = s;
		reason = why;
		status();
	};
	const notify = (c: any, text: string, type = "info") => {
		try {
			c?.ui?.notify ? c.ui.notify(safe(text), type) : console.log(safe(text));
		} catch {}
	};

	const write = (req: Record<string, unknown>) => {
		const id = ++reqId;
		sock?.write(JSON.stringify({ id, ...req }) + "\n");
		return id;
	};
	// request sends req on the session connection and resolves with its result.
	const sessionRequest = (req: Record<string, unknown>, signal?: AbortSignal): Promise<any> =>
		new Promise((resolve, reject) => {
			if (signal?.aborted) return reject(new Error("mesh request cancelled"));
			if (!sock || state !== "connected") return reject(new Error(`mesh is ${state === "off" ? "not connected" : state}`));
			// Same bound as the CLI: an oversized line would make the daemon drop the connection.
			const size = Buffer.byteLength(JSON.stringify({ id: reqId + 1, ...req })) + 1;
			if (size >= MAX_FRAME) return reject(new Error(`message too large (${size} bytes encoded, limit ${MAX_FRAME}): the native tool never truncates or splits the original. Put the body in a file and use the shell CLI: \`${MESH} send -ref ./body.md <to> '<short summary>'\` or \`${MESH} reply -ref ./body.md <message-id> '<short summary>'\`. The native files field only lists paths and does not attach them.`));
			const s = sock;
			const id = write(req);
			const onAbort = () => {
				const pending = replies.get(id);
				if (!pending) return;
				clearTimeout(pending.timer);
				replies.delete(id);
				pending.reject(new Error("mesh request cancelled; outcome unknown"));
			};
			const cleanup = () => signal?.removeEventListener("abort", onAbort);
			const timer = setTimeout(() => {
				replies.delete(id);
				cleanup();
				reject(new Error("mesh request timed out; outcome unknown"));
				s.destroy();
			}, 10_000);
			timer.unref?.();
			replies.set(id, {
				resolve: (value) => { cleanup(); resolve(value); },
				reject: (error) => { cleanup(); reject(error); }, timer,
			});
			signal?.addEventListener("abort", onAbort, { once: true });
			if (signal?.aborted) onAbort();
		});
	const ack = (ids: string[]) => {
		if (!ids.length) return;
		write({ op: "ack", ids });
		recent.push(...ids);
		recent.splice(0, Math.max(0, recent.length - 500));
	};
	const failReplies = (why: string) => {
		for (const r of replies.values()) {
			clearTimeout(r.timer);
			r.reject(new Error(why));
		}
		replies.clear();
	};

	// Event bursts coalesce to at most one observation/second; idle heartbeat is 10s.
	function queueObservation(progress = false) {
		if (!sessionId) return;
		observationDirty = true;
		progressPending ||= progress;
		if (observationState !== "active" || observing || observationTimer) return;
		observationTimer = setTimeout(() => {
			observationTimer = undefined;
			void observe();
		}, Math.max(0, 1000 - (Date.now() - lastObservation)));
		observationTimer.unref?.();
	}

	async function observe() {
		if (observationState !== "active" || state !== "connected" || !sessionId) return;
		const s = sock, id = sessionId;
		let activity = "unknown";
		try {
			// agent_end can precede retry/recovery; read the host at publication time.
			const idle = ctx?.isIdle?.();
			if (typeof idle === "boolean") activity = idle ? "idle" : "busy";
		} catch {} // an unavailable native signal is not evidence of idle
		let context = null;
		try {
			const usage = ctx?.getContextUsage?.();
			if (Number.isSafeInteger(usage?.tokens) && usage.tokens >= 0 && Number.isSafeInteger(usage?.contextWindow) && usage.contextWindow > 0)
				context = { tokens: usage.tokens, window: usage.contextWindow };
		} catch {} // unknown during compaction or on older hosts
		const progress = progressPending;
		progressPending = observationDirty = false;
		observing = true;
		lastObservation = Date.now();
		try {
			await sessionRequest({ op: "observe", progress, presence: {
				state: promptDepth ? "waiting" : activity, waiting_for: promptDepth ? "prompt" : undefined,
				provider: ctx?.model?.provider, model: ctx?.model?.id,
				active_tools: [...new Set(activeTools.values())].slice(0, 8), context, metrics,
			} });
		} catch (err: any) {
			if (sock === s && sessionId === id && state === "connected") {
				stopObserving("unavailable"); // metadata failure must not break message delivery
				notify(ctx, `agent-mesh presence unavailable: ${err?.code || "connection error"}`, "warning");
			}
		} finally {
			if (sock === s && sessionId === id) {
				observing = false;
				if (observationDirty) queueObservation();
			}
		}
	}

	function stopObserving(next = "off") {
		clearTimeout(observationTimer);
		clearInterval(heartbeat);
		observationTimer = heartbeat = undefined;
		observationState = next;
		observing = false;
	}

	// The daemon's capabilities, asked once per connection: a daemon cannot change under one.
	let capsSock: net.Socket | undefined;
	let caps: any;
	async function capabilities(signal?: AbortSignal) {
		const s = sock;
		if (s && capsSock === s) return caps;
		const value = await sessionRequest({ op: "protocol" }, signal);
		if (sock === s) [capsSock, caps] = [s, value];
		return value;
	}

	async function startObserving(s: net.Socket, id: string) {
		try {
			const offered = await capabilities();
			if (sock !== s || sessionId !== id) return;
			if (!(offered?.coordination >= 1)) return stopObserving("unsupported");
			observationState = "active";
			heartbeat = setInterval(() => queueObservation(), 10_000);
			heartbeat.unref?.();
			queueObservation();
		} catch (err: any) {
			if (sock === s && sessionId === id)
				stopObserving(err?.code === "bad_request" || err?.code === "not_registered" ? "unsupported" : "unavailable");
		}
	}

	// Ignore host events for a session that has already been switched away from.
	function currentContext(c?: any) {
		if (!sessionId || (c && c.sessionManager?.getSessionId() !== sessionId)) return false;
		if (c) ctx = c;
		return true;
	}

	async function syncName() {
		if (state !== "connected" || nameSyncing || !sessionId) return;
		const name = sessionName();
		if (!name || name === sentName) return;
		const s = sock;
		const id = sessionId;
		nameSyncing = true;
		try {
			await sessionRequest({ op: "hello", session: { id, name } });
			if (sock !== s || sessionId !== id) return;
			sentName = name; // only cache accepted updates, so failed renames can retry
			const list = await sessionRequest({ op: "list" });
			if (sock !== s || sessionId !== id) return;
			myName = list?.find?.((x) => x.id === id)?.name;
			status();
		} catch {
			if (sock === s) s?.destroy(); // reconnect publishes the latest name
		} finally {
			if (sock === s && !s?.destroyed && sessionId === id) {
				nameSyncing = false;
				if (sessionName() !== sentName) void syncName();
			}
		}
	}

	function connect() {
		clearTimeout(retry);
		if (!sessionId) return;
		const id = sessionId;
		const s = net.createConnection(SOCKET);
		s.setEncoding("utf8"); // one decoder per stream: a rune split across chunks stays whole
		sock = s;
		let buf = "";
		let helloId = 0;
		const handshake = setTimeout(() => s.destroy(), 10_000);
		handshake.unref?.();
		s.on("connect", () => {
			if (sock !== s) return s.destroy(); // replaced (session switch) before it connected
			backoff = 250;
			started = false; // a later outage (e.g. daemon upgrade) may start it again
			sentName = sessionName();
			helloId = write({ op: "hello", subscribe: true, session: { id, name: sentName, harness: HARNESS, cwd: ctx?.cwd ?? process.cwd(), pid: process.pid } });
		});
		s.on("data", (chunk) => {
			if (sock !== s) return;
			buf += chunk;
			let nl: number;
			while ((nl = buf.indexOf("\n")) >= 0) {
				const line = buf.slice(0, nl);
				buf = buf.slice(nl + 1);
				try {
					let frame;
					try {
						frame = JSON.parse(line);
					} catch {
						continue;
					}
					if (frame.event === "message" && frame.message) {
						deliver(frame.message);
					} else if (frame.id === helloId) {
						clearTimeout(handshake);
						if (frame.error) {
							setState("unavailable", frame.error.code || "hello failed");
							s.destroy();
						} else {
							everConnected = true;
							failures = 0;
							setState("connected");
							void startObserving(s, id);
							ack([...lateAcks]);
							lateAcks.clear();
							// A list that does not come leaves the session where it is.
							// ast-grep-ignore
							sessionRequest({ op: "list" })
								.then((list) => {
									if (sock !== s || sessionId !== id) return;
									myName = list?.find?.((x) => x.id === id)?.name;
									status();
									void syncName();
								})
								.catch(() => {});
						}
					} else if (replies.has(frame.id)) {
						const r = replies.get(frame.id);
						clearTimeout(r.timer);
						replies.delete(frame.id);
						if (frame.error) r.reject(Object.assign(new Error(frame.error.message || frame.error.code), { code: frame.error.code }));
						else r.resolve(frame.result);
					}
				} catch {
					try { console.error("agent-mesh: bad mesh frame", safe(line.slice(0, 200))); } catch {}
				}
			}
		});
		s.on("error", (err: any) => {
			started ||= meshStartDaemon(err);
		});
		s.on("close", () => {
			clearTimeout(handshake);
			if (sock !== s || sessionId !== id) return; // replaced or shut down
			sock = undefined;
			nameSyncing = false;
			stopObserving();
			failReplies("mesh connection closed");
			failures++;
			if (everConnected) setState("reconnecting");
			else if (failures >= 3) setState("unavailable", "daemon not reachable, retrying");
			else setState("connecting");
			retry = setTimeout(connect, backoff);
			retry.unref?.();
			backoff = Math.min(backoff * 2, 10_000);
		});
	}

	function deliver(m: any, released = false) {
		if (!ctx || !sessionId) return; // not acked: stays queued, replayed on the next connect
		if (lateAcks.has(m.id) || deferred.has(m.id) || inflight.has(m.id) || compacting.has(m.id)) return;
		if (recent.includes(m.id)) return void write({ op: "ack", ids: [m.id] }); // ack was lost: re-ack, do not show again
		if (!released && typeof pi.events?.emit === "function") {
			const generation = deliveryGeneration;
			let resumed = false;
			const request = { version: 1, sessionId, deferred: false, deliver: () => {
				if (resumed || generation !== deliveryGeneration) return;
				resumed = true;
				compacting.delete(m.id);
				deliver(m, true); // bypass the coordinator, but retain persistence ACKs
			} };
			compacting.add(m.id);
			try {
				pi.events.emit("smart-compact:defer-delivery", request);
			} catch {
				resumed = true;
				compacting.delete(m.id);
				sock?.destroy(); // failed coordination: leave mail unacked for replay
				return;
			}
			if (!request.deferred) request.deliver(); // no listener: normal delivery, once
			return;
		}
		const content = modelText(m, nativeMessagingActive());
		const bytes = meshBytes(content);
		if (deliveryBytes + bytes > BATCH_MAX) {
			deferred.set(m.id, m);
			status();
			return;
		}
		inflight.set(m.id, { m, bytes });
		deliveryBytes += bytes;
		try {
			pi.sendMessage({ customType: TYPE, content, display: true, details: { ...m, session: sessionId } }, ctx.isIdle() ? { triggerTurn: true } : { deliverAs: "steer" });
		} catch {
			deliveryBytes -= bytes;
			inflight.delete(m.id);
			sock?.destroy(); // unacked mail is replayed after reconnect
		}
	}

	function flushDeferred() {
		const msgs = [...deferred.values()].filter((m) => !handed.has(m.id));
		for (const m of msgs) {
			deferred.delete(m.id);
			deliver(m);
		}
		status();
	}

	function stop() {
		deliveryGeneration++;
		compacting.clear();
		stopObserving();
		promptDepth = 0;
		activeTools.clear();
		metrics = null;
		responseStarted = firstDeltaAt = undefined;
		observationDirty = progressPending = false;
		lastObservation = 0;
		clearTimeout(retry);
		stopNameWatch?.();
		stopNameWatch = undefined;
		nameSyncing = false;
		const s = sock;
		sessionId = undefined;
		sock = undefined;
		failReplies("mesh session ended");
		// Deferred mail was never acked: it stays queued for that session.
		deferred.clear();
		inflight.clear();
		deliveryBytes = 0;
		handed.clear();
		lateAcks.clear(); // unacked: replayed to that session later (at-least-once)
		everConnected = false;
		failures = 0;
		myName = undefined;
		setState("off");
		if (s && !s.destroyed) {
			s.write(JSON.stringify({ id: ++reqId, op: "bye" }) + "\n");
			s.end();
		}
	}

	function nativeMessagingActive() {
		try {
			return nativeRegistered && (!pi.getActiveTools || pi.getActiveTools().includes(TYPE));
		} catch {
			return false;
		}
	}

	if (typeof pi.registerTool === "function") {
		pi.registerTool({
			name: TYPE, label: "Agent mesh", loadMode: "essential", approval: "write",
			description: "Send, ask or reply to another agent in this mesh. Use readable spacing and preserve paths/code verbatim. Asks are asynchronous. The compact result means broker acceptance, not read or task completion.",
			parameters: MESSAGE_PARAMETERS,
			async execute(_toolCallId, params, signal, _onUpdate, c) {
				if (!currentContext(c)) throw new Error("the mesh session changed; retry in the current session");
				validateMessageParameters(params);
				if (!params.summary.trim()) throw new Error("summary must not be blank");
				if (params.action === "reply") {
					if (!params.reply_to?.trim() || params.to !== undefined) throw new Error("reply requires reply_to and no to field");
				} else if (!params.to?.trim() || params.reply_to !== undefined) {
					throw new Error("send/ask requires to and no reply_to field");
				}
				const parts = [params.summary];
				if (params.constraints?.length) parts.push("Constraints:\n" + params.constraints.map((s) => `- ${s}`).join("\n"));
				if (params.files?.length) parts.push("Files:\n" + params.files.map((s) => `- ${s}`).join("\n"));
				if (params.details) parts.push(params.details);
				let attempted = false;
				try {
					if (signal?.aborted) throw new Error("mesh request cancelled before sending");
					attempted = true;
					const m = await sessionRequest({
						op: "send", text: parts.join("\n\n"),
						to: params.action === "reply" ? undefined : params.to,
						reply_to: params.action === "reply" ? params.reply_to : undefined,
						expects_reply: params.action === "ask", no_wait: params.action === "ask",
					}, signal);
					const receipt = { id: m.id, to: m.to, status: "broker_accepted", at: m.at };
					return { content: [{ type: "text", text: JSON.stringify(receipt) }], details: receipt };
				} catch (error: any) {
					throw new Error(JSON.stringify({
						status: !attempted ? "not_sent" : error?.code ? "rejected" : "unknown",
						error: clip(safe(error?.message ?? error), 1000),
					}));
				}
			},
		});
		nativeRegistered = true;
	}

	pi.on("session_start", (_event, c) => {
		ctx = c;
		const id = c.sessionManager.getSessionId();
		if (id === sessionId && sock) return status();
		stop();
		sessionId = id;
		setState("connecting");
		connect();
		stopNameWatch = c.sessionManager.onSessionNameChanged?.(() => void syncName());
	});

	pi.on("session_info_changed", () => void syncName());
	pi.on("model_select", (_event, c) => { if (currentContext(c)) queueObservation(); });
	pi.on("agent_start", (_event, c) => {
		if (!currentContext(c)) return;
		queueObservation(true);
	});
	pi.on("ui_prompt_start", (_event, c) => {
		if (!currentContext(c)) return;
		promptDepth++;
		queueObservation(true);
	});
	pi.on("ui_prompt_end", (_event, c) => {
		if (!currentContext(c)) return;
		promptDepth = Math.max(0, promptDepth - 1);
		queueObservation(true);
	});
	pi.on("tool_execution_start", (event, c) => {
		if (!currentContext(c)) return;
		activeTools.set(event.toolCallId, String(event.toolName));
		queueObservation(true);
	});
	pi.on("tool_execution_update", (_event, c) => { if (currentContext(c)) queueObservation(true); });
	pi.on("tool_execution_end", (event, c) => {
		if (!currentContext(c)) return;
		activeTools.delete(event.toolCallId);
		queueObservation(true);
	});
	pi.on("message_start", (event, c) => {
		if (!currentContext(c) || event.message?.role !== "assistant") return;
		responseStarted = event.message.timestamp;
		firstDeltaAt = undefined;
		queueObservation(true);
	});
	pi.on("message_update", (event, c) => {
		if (!currentContext(c) || event.message?.role !== "assistant") return;
		if (["text_delta", "thinking_delta", "toolcall_delta"].includes(event.assistantMessageEvent?.type)) {
			firstDeltaAt ??= Date.now();
			queueObservation(true);
		}
	});

	pi.on("session_shutdown", () => {
		stop();
		try {
			ctx?.ui?.setStatus?.(STATUS, undefined);
		} catch {}
	});

	// All cards wait for message_end and a completed turn before ACK: sendMessage
	// may only queue a steer in memory. A session switch before persistence must replay it.
	pi.on("message_end", (event, c) => {
		if (!currentContext(c)) return;
		if (event.message?.role === "assistant") {
			metrics = requestMetrics(event.message, event.message.timestamp === responseStarted ? firstDeltaAt : undefined);
			responseStarted = firstDeltaAt = undefined;
			queueObservation(true);
		}
		const d = event?.message?.customType === TYPE ? event.message.details : undefined;
		if (!d || d.session !== sessionId) return;
		for (const m of Array.isArray(d.batch) ? d.batch : [d]) {
			if (deferred.has(m.id) || inflight.has(m.id)) handed.add(m.id);
		}
	});
	const ackHanded = () => {
		const ids = [...handed];
		handed.clear();
		for (const id of ids) {
			deferred.delete(id);
			inflight.delete(id);
		}
		if (sock && state === "connected") ack(ids);
		else for (const id of ids) lateAcks.add(id); // acked after the next hello; replays skipped
		status();
	};
	pi.on("turn_end", ackHanded);
	pi.on("agent_end", (_event, c) => {
		if (!currentContext(c)) return;
		ackHanded();
		// pi drains its steer queue before agent_end, so a card still in flight was dropped:
		// the TUI's Esc clears the queue. Defer it for the next natural turn or settled idle.
		// After an RPC or SDK abort pi keeps its queue, so the card can show twice there
		// (at-least-once).
		for (const [id, { m }] of inflight) deferred.set(id, m);
		inflight.clear();
		status();
		activeTools.clear();
		queueObservation(true);
	});

	pi.on("agent_settled", (event, c) => {
		if (!currentContext(c)) return;
		queueObservation(true); // aborts also end activity, but must not restart queued work
		let idle = false;
		try {
			idle = ctx?.isIdle() === true;
		} catch {} // an unavailable native signal is not evidence of idle
		if (event.aborted || !idle) return;
		deliveryBytes = [...inflight.values()].reduce((sum, x) => sum + x.bytes, 0);
		flushDeferred();
	});

	pi.on("before_agent_start", (event) => {
		if (!sessionId) return;
		// Pending steers already belong to this run; do not grant them a second budget.
		deliveryBytes = [...inflight.values()].reduce((sum, x) => sum + x.bytes, 0);
		void syncName();
		const note = fill(nativeMessagingActive() ? TEXT.nativeInstruction : TEXT.instruction, { cli: MESH, session: sessionId });
		const sp = event.systemPrompt;
		const result: any = {};
		if (event.systemPromptOptions?.sections) event.systemPromptOptions.sections[TYPE] = note;
		else result.systemPrompt = Array.isArray(sp) ? [...sp, note] : `${sp}\n\n${note}`;
		// Deferred mail joins this turn.
		// Reserve the largest header/notice first; unselected mail remains unacked.
		const batch = [];
		const texts = [];
		const available = [...deferred.keys()].filter((id) => !handed.has(id)).length;
		const heading = (n: number) => `**agent-mesh: ${n} deferred message(s)**\n\n`;
		const waiting = (n: number) => `\n\n(${n} more waiting; they follow on a later turn.)`;
		const separator = "\n\n---\n\n";
		let size = deliveryBytes + meshBytes(heading(available) + waiting(available));
		for (const m of deferred.values()) {
			if (handed.has(m.id)) continue;
			const t = modelText(m, nativeMessagingActive());
			const added = meshBytes(t) + (batch.length ? meshBytes(separator) : 0);
			if (size + added > BATCH_MAX) break;
			batch.push(m);
			texts.push(t);
			size += added;
		}
		const more = available - batch.length;
		if (batch.length) {
			result.message = {
				customType: TYPE,
				content:
					heading(batch.length) + texts.join(separator) + (more > 0 ? waiting(more) : ""),
				display: true,
				details: { batch, session: sessionId },
			};
			deliveryBytes += meshBytes(result.message.content);
		}
		return result;
	});
}
