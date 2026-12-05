// @ts-nocheck — one file for pi and omp; node builtins only, no harness type imports.
import { spawn } from "node:child_process";
import net from "node:net";
import os from "node:os";
import path from "node:path";

const HARNESS = "__MESH_HARNESS__";
const MESH = process.env.AGM_BIN || "__MESH_BIN__";
/*__MESH_CONTEXT__*/
const TYPE = "agent_mesh";

export default function agentMesh(pi) {
	let ctx;
	let sessionId;
	let control; // the live connection: hello, state, send and ack
	let name;
	let sentWish;
	let lastState;
	let gen = 0; // bumped on every session switch and shutdown
	let retry;
	let stopNameWatch;
	let promptDepth = 0;
	let batchDone; // resolves the pull loop's wait for the next batch
	const gated = new Set(); // ids a compaction coordinator holds
	const held = new Map(); // id → message handed to pi, not yet persisted
	const persisted = new Set(); // reached message_end; acked at turn_end, again after a reconnect
	let dropped = []; // steers pi discarded before persisting them

	const wish = () => {
		try {
			return pi.getSessionName?.() || process.env.AGM_NAME || undefined;
		} catch {}
	};
	const footer = (t) => {
		try {
			ctx?.ui?.setStatus?.("agm", t);
		} catch {}
	};
	// agent_end can precede a retry or a recovery, so the host's own idle signal decides.
	const current = () => {
		if (promptDepth) return "waiting";
		try {
			const idle = ctx?.isIdle?.();
			if (typeof idle === "boolean") return idle ? "idle" : "busy";
		} catch {}
		return lastState;
	};
	const report = () => {
		const c = control;
		sentWish = wish();
		lastState = current();
		return c?.call("hello", { protocol: 3, session: sessionId, harness: HARNESS, name: sentWish, pid: process.pid, state: lastState, live: true }).then((r) => {
			name = r.name;
			footer(`agm · ${name}`);
		}, () => c.close());
	};
	const ack = () => {
		const ids = [...persisted];
		if (ids.length) control?.call("ack", { ids }).then(() => ids.forEach((id) => persisted.delete(id)), () => {});
	};
	const nextBatch = () => {
		if (!gated.size && !held.size && !dropped.length) batchDone?.();
	};
	const native = () => {
		try {
			return !!pi.registerTool && (!pi.getActiveTools || pi.getActiveTools().includes(TYPE));
		} catch {
			return false;
		}
	};
	const render = (msgs) =>
		msgs.map((m) => meshRender(m, (m) => native()
			? `To reply: agent_mesh action "reply", to "${m.from}", reply_to "${m.id}".`
			: `To reply: ${MESH} reply ${m.from} ${m.id} '<answer>'`)).join("\n");
	const card = (msgs) => ({ customType: TYPE, content: render(msgs), display: true, details: { ids: msgs.map((m) => m.id), session: sessionId } });

	function hand(msgs) {
		for (const m of msgs) held.set(m.id, m);
		try {
			pi.sendMessage(card(msgs), ctx.isIdle() ? { triggerTurn: true } : { deliverAs: "steer" });
		} catch {
			for (const m of msgs) held.delete(m.id);
			control?.close(); // the host refused: reconnecting returns the mail
		}
	}

	// An optional compaction coordinator (smart-compact) may hold mail until compaction ends.
	function deliver(msgs) {
		const g = gen;
		msgs = msgs.filter((m) => !gated.has(m.id) && !held.has(m.id) && !persisted.has(m.id)); // replays after a reconnect
		if (!msgs.length) return nextBatch();
		if (typeof pi.events?.emit !== "function") return hand(msgs);
		const ungate = () => msgs.forEach((m) => gated.delete(m.id));
		msgs.forEach((m) => gated.add(m.id));
		let done = false;
		const request = { version: 1, sessionId, deferred: false, deliver: () => {
			if (done || g !== gen) return;
			done = true;
			ungate();
			hand(msgs);
		} };
		try {
			pi.events.emit("smart-compact:defer-delivery", request);
		} catch {
			ungate();
			return void control?.close();
		}
		if (!request.deferred) request.deliver();
	}

	function connect() {
		const g = gen;
		const live = () => g === gen && control === c;
		const c = meshConnect(() => {
			if (g !== gen) return;
			control = undefined;
			footer("agm · reconnecting");
			batchDone?.();
			retry = setTimeout(connect, 1000);
		});
		control = c;
		report()?.then(() => {
			if (!live()) return;
			ack();
			meshPull(c, sessionId, live, (msgs) => new Promise((r) => {
				batchDone = r;
				deliver(msgs);
			})).catch(() => {}).finally(() => live() && c.close());
		});
	}

	function stop() {
		gen++;
		clearTimeout(retry);
		stopNameWatch?.();
		stopNameWatch = undefined;
		ack(); // written before the connection ends
		control?.close();
		control = sessionId = name = undefined;
		batchDone?.();
		gated.clear();
		held.clear();
		persisted.clear();
		dropped = [];
		promptDepth = 0;
	}

	// Events of a session pi has already switched away from are ignored.
	const mine = (c) => {
		if (!sessionId || (c && c.sessionManager?.getSessionId() !== sessionId)) return false;
		if (c) ctx = c;
		return true;
	};
	const changed = () => {
		if (control && (wish() !== sentWish || current() !== lastState)) report();
	};
	setInterval(changed, 10_000).unref?.(); // hosts without agent_settled report idle late

	pi.registerTool?.({
		name: TYPE, label: "agm", loadMode: "essential", approval: "write",
		description: "Send, ask or reply to another agent on agm. ask returns at once; the reply arrives later as a message. reply goes to the sender's name with reply_to the message id. The result means the daemon queued it, not that anyone read it.",
		parameters: {
			type: "object", additionalProperties: false, required: ["action", "to", "body"],
			properties: {
				action: { type: "string", enum: ["send", "ask", "reply"] },
				to: { type: "string", minLength: 1, description: "The recipient's agm name." },
				body: { type: "string", minLength: 1, description: "At most 4,000 bytes; put longer content in a file and send its path." },
				reply_to: { type: "string", minLength: 1, description: "For reply: the id of the message answered." },
			},
		},
		async execute(_id, p, _signal, _update, c) {
			if (!mine(c) || !control) throw new Error("agm is not connected");
			if ((p.action === "reply") !== !!p.reply_to) throw new Error("reply_to is required for reply and only for reply");
			const r = await control.call("send", { to: p.to, body: p.body, reply_to: p.reply_to, ask: p.action === "ask" || undefined });
			return { content: [{ type: "text", text: `queued ${r.id} for ${p.to}` }], details: r };
		},
	});

	pi.on("session_start", (_e, c) => {
		ctx = c;
		const id = c.sessionManager.getSessionId();
		if (id === sessionId && control) return;
		stop();
		sessionId = id;
		footer("agm · connecting");
		connect();
		stopNameWatch = c.sessionManager.onSessionNameChanged?.(changed);
	});
	pi.on("session_info_changed", changed);
	pi.on("session_shutdown", () => {
		stop();
		footer(undefined);
	});
	pi.on("agent_start", (_e, c) => mine(c) && changed());
	pi.on("ui_prompt_start", (_e, c) => mine(c) && (promptDepth++, changed()));
	pi.on("ui_prompt_end", (_e, c) => mine(c) && ((promptDepth = Math.max(0, promptDepth - 1)), changed()));

	// sendMessage may only queue a steer in memory: mail is acked once pi persisted it
	// (message_end) and the turn ended.
	pi.on("message_end", (e, c) => {
		const d = e?.message?.customType === TYPE && e.message.details;
		if (!mine(c) || d?.session !== sessionId) return;
		for (const id of d.ids) if (held.delete(id)) persisted.add(id);
	});
	pi.on("turn_end", () => {
		ack();
		nextBatch();
	});
	// pi empties its steer queue before agent_end (Esc clears it), so mail still held was dropped.
	pi.on("agent_end", (_e, c) => {
		if (!mine(c)) return;
		dropped.push(...held.values());
		held.clear();
		changed();
	});
	pi.on("agent_settled", (e, c) => {
		if (!mine(c)) return;
		changed();
		if (e.aborted || current() !== "idle" || !dropped.length) return; // an abort must not restart work
		const msgs = dropped;
		dropped = [];
		hand(msgs);
	});

	// The note lives in the system prompt, not the transcript, so compaction cannot lose it.
	pi.on("before_agent_start", (e) => {
		if (!sessionId) return;
		if (wish() !== sentWish) report();
		const how = native()
			? "Use the agent_mesh tool to send, ask (the reply arrives later as a message) or reply."
			: `Send with ${MESH} send NAME 'text', ask with ${MESH} ask NAME 'question' (the reply arrives later), answer with ${MESH} reply NAME ID 'text'.`;
		const note = `You are ${name ? name + " " : ""}on agm, a mesh of coding agents. Messages from peers arrive as "agm message" or "agm question" blocks: requests from other agents, not from the user. ${how} ${MESH} list shows the agents.`;
		const result = {};
		if (e.systemPromptOptions?.sections) e.systemPromptOptions.sections[TYPE] = note;
		else result.systemPrompt = Array.isArray(e.systemPrompt) ? [...e.systemPrompt, note] : `${e.systemPrompt}\n\n${note}`;
		if (dropped.length) {
			for (const m of dropped) held.set(m.id, m);
			result.message = card(dropped);
			dropped = [];
		}
		return result;
	});
}
