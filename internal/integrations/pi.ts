// @ts-nocheck — one file for pi and omp; node builtins only, no harness type imports.

const HARNESS = "__MESH_HARNESS__";
const MESH = process.env.AGM_BIN || "__MESH_BIN__";
/*__MESH_CONTEXT__*/
const TYPE = "agent_mesh";
// The note names the binary by path while that stays within protocol.md's 600 bytes: with a name of
// 32 the note is 330 + 4 x the path, so from 68 characters on it says agm and leaves the path to PATH.
const NOTE_MESH = SHELL_MESH.length > 67 ? "agm" : SHELL_MESH;

export default function agentMesh(pi) {
	let ctx;
	let sessionId;
	let session; // meshSession: hello, state, send and ack
	let name;
	let gen = 0; // bumped on every session switch and shutdown
	let stopNameWatch;
	let promptDepth = 0;
	let batchDone; // resolves the pull loop's wait for the next batch
	const gated = new Set(); // ids a compaction coordinator holds
	const held = new Map(); // id → message handed to pi, not yet persisted
	const persisted = new Set(); // reached message_end; acked at turn_end, again after a reconnect
	const ackedSinceTake = new Set(); // the inbox answer in flight can predate a successful ack
	const dropped = new Map(); // steers pi set aside at agent_end: a retry may still persist them

	const wish = () => (ctx.sessionManager.titleSource !== "auto" && pi.getSessionName()) || process.env.AGM_NAME || undefined;
	const footer = (t) => {
		try {
			ctx?.ui?.setStatus?.("agm", t);
		} catch {}
	};
	// agent_end can precede a retry or a recovery, so the host's own idle signal decides.
	const current = () => (promptDepth ? "waiting" : ctx.isIdle() ? "idle" : "busy");
	const ack = (c = session) => {
		if (!persisted.size) return;
		const ids = [...persisted];
		const calls = [];
		// A full inbox of short messages can exceed the 65,536-byte request limit.
		for (let i = 0; i < ids.length; i += 1024) {
			const chunk = ids.slice(i, i + 1024);
			calls.push(c.call("ack", { ids: chunk }).then(() => {
				if (session !== c) return;
				for (const id of chunk) if (persisted.delete(id)) ackedSinceTake.add(id);
			}));
		}
		return Promise.allSettled(calls);
	};
	const pending = () => gated.size || held.size || dropped.size;
	const native = () => pi.getActiveTools().includes(TYPE);
	const render = (msgs) =>
		msgs.map((m) => meshRender(m, (m) => native()
			? `To reply: agent_mesh action "reply", reply_to "${m.id}".`
			: `To reply: ${SHELL_MESH} reply ${m.id} '<answer>'`)).join("\n");
	const card = (msgs) => ({ customType: TYPE, content: render(msgs), display: true, details: { ids: msgs.map((m) => m.id), session: sessionId } });

	function hand(msgs) {
		for (const m of msgs) held.set(m.id, m);
		try {
			pi.sendMessage(card(msgs), ctx.isIdle() ? { triggerTurn: true } : { deliverAs: "steer" });
		} catch {
			for (const m of msgs) held.delete(m.id);
			session?.reset(); // the host refused: reconnecting returns the mail
		}
	}

	// An optional compaction coordinator (smart-compact) may hold mail until compaction ends.
	function deliver(msgs) {
		const g = gen;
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
			return void session?.reset();
		}
		if (!request.deferred) request.deliver();
	}

	// A reconnect can return both the pending batch and newer mail.
	async function take(msgs, live) {
		msgs = msgs.filter(({ id }) => !gated.has(id) && !held.has(id) && !dropped.has(id)
			&& !persisted.has(id) && !ackedSinceTake.has(id));
		ackedSinceTake.clear();
		if (pending()) await new Promise((r) => (batchDone = r));
		if (!live() || !msgs.length) return;
		return new Promise((r) => {
			batchDone = r;
			deliver(msgs);
		});
	}

	function stop() {
		gen++;
		stopNameWatch?.();
		stopNameWatch = undefined;
		session?.stop(ack);
		session = sessionId = name = undefined;
		batchDone?.();
		gated.clear();
		held.clear();
		persisted.clear();
		ackedSinceTake.clear();
		dropped.clear();
		promptDepth = 0;
	}

	// Events of a session pi has already switched away from are ignored.
	const offMesh = (c) => c?.agent?.kind === "sub" // omp names its subagents, an advisor's tool calls included
		|| (c?.hasUI === false && c?.mode !== "rpc") // would take the pid of the session that joined
		|| (c?.mode === "rpc" && process.env.AGM_AGENT_PID === String(process.ppid)); // a delegate a joined agent started directly; with a terminal it may be omp's /restart
	const mine = (c) => {
		if (!sessionId || (c && c.sessionManager?.getSessionId() !== sessionId)) return false;
		if (c) ctx = c;
		return true;
	};
	const changed = () => session?.update();

	pi.registerTool({
		name: TYPE, label: "agm", loadMode: "essential", approval: "write",
		description: "Send, ask or reply to another agent on agm. ask returns at once; the reply arrives later as a message. For reply, use the message id in reply_to instead of a name. The result means the daemon queued it, not that anyone read it.",
		parameters: {
			type: "object", additionalProperties: false, required: ["action", "body"],
			properties: {
				action: { type: "string", enum: ["send", "ask", "reply"] },
				to: { type: "string", minLength: 1, description: "Required for send and ask: the recipient's agm name." },
				body: { type: "string", minLength: 1, description: "At most 4,000 bytes, two more for each line after the first; put longer content in a file and send its path." },
				reply_to: { type: "string", minLength: 1, description: "For reply: the id of the message answered." },
			},
		},
		async execute(_id, p, _signal, _update, c) {
			if (offMesh(c)) throw new Error(`agm: subagents, RPC delegates and sessions without a UI do not join the mesh. From a shell the agm command acts as the session that did (agm whoami says which): ${SHELL_MESH} send <name> '<text>'`);
			if (!mine(c) || !session?.connected()) throw new Error("agm is not connected");
			if ((p.action === "reply") !== !!p.reply_to) throw new Error("reply_to is required for reply and only for reply");
			if (!p.reply_to && !p.to) throw new Error("to is required for send and ask");
			const to = p.reply_to ? undefined : p.to;
			const r = await session.call("send", { to, body: p.body, reply_to: p.reply_to, ask: p.action === "ask" || undefined }).catch((e) => {
				throw e.code === 3 ? new Error("the text is over 4,000 bytes, two more for each line after the first; put it in a file and send the path") : e;
			});
			return { content: [{ type: "text", text: `queued ${r.id}` + (to ? ` for ${to}` : "") }], details: r };
		},
	});

	const start = (c) => {
		if (offMesh(c)) return;
		ctx = c;
		const id = c.sessionManager.getSessionId();
		if (id === sessionId && session?.connected()) return;
		stop();
		sessionId = id;
		footer("agm · connecting");
		session = meshSession(() => ({ session: id, harness: HARNESS, name: wish(), pid: process.pid, state: current() }), {
			named: (n, first) => {
				name = n;
				process.env.AGM_AGENT_PID = String(process.pid); // once joined: a child process compares its parent with it
				footer(`agm · ${n}`);
				if (first) ack();
			},
			status: footer,
			closed: () => batchDone?.(),
			take,
		});
		stopNameWatch = c.sessionManager.onSessionNameChanged?.(changed);
	};
	pi.on("session_start", (_e, c) => start(c));
	// omp switches sessions inside one process, with no shutdown: /new, /fork and /resume.
	pi.on("session_switch", (_e, c) => start(c));
	pi.on("session_info_changed", changed);
	pi.on("session_shutdown", (_e, c) => {
		if (!mine(c)) return;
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
		for (const id of d.ids) {
			if (held.delete(id) || dropped.delete(id)) persisted.add(id);
		}
	});
	pi.on("turn_end", (_e, c) => {
		if (!mine(c)) return;
		ack();
		if (!pending()) batchDone?.();
	});
	// Esc empties pi's steer queue before agent_end, but an error keeps it for the retry run;
	// either way mail still held is set aside until the run settles.
	pi.on("agent_end", (_e, c) => {
		if (!mine(c)) return;
		for (const [id, m] of held) dropped.set(id, m);
		held.clear();
		changed();
	});
	pi.on("agent_settled", (e, c) => {
		if (!mine(c)) return;
		changed();
		if (e.aborted || current() !== "idle" || !dropped.size) return; // an abort must not restart work
		const msgs = [...dropped.values()];
		dropped.clear();
		hand(msgs);
	});

	// The note lives in the system prompt, not the transcript, so compaction cannot lose it.
	pi.on("before_agent_start", (e, c) => {
		if (!mine(c)) return;
		changed();
		const how = native()
			? "Use the agent_mesh tool."
			: `Send with ${NOTE_MESH} send NAME 'text', ask with ${NOTE_MESH} ask [--async] NAME 'question' (default: 100 s), reply with ${NOTE_MESH} reply ID 'text'.`;
		const note = `You are ${name ? name + " " : ""}on agm, a mesh of coding agents. Messages from peers arrive as "agm message" or "agm question" blocks: requests from other agents, not from the user. ${how} ${NOTE_MESH} list shows the agents.`;
		const result = {};
		if (e.systemPromptOptions?.sections) e.systemPromptOptions.sections[TYPE] = note;
		else result.systemPrompt = Array.isArray(e.systemPrompt) ? [...e.systemPrompt, note] : `${e.systemPrompt}\n\n${note}`;
		if (dropped.size) {
			for (const [id, m] of dropped) held.set(id, m);
			result.message = card([...dropped.values()]);
			dropped.clear();
		}
		return result;
	});
}
