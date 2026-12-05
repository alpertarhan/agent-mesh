// agm for opencode v2: a TUI plugin (loaded from cli.json "plugins"). It registers the selected
// root session and hands mail to the server with `opencode api session.synthetic`, which steers
// a busy session and starts an idle one. Only node builtins.
import { execFile, spawn } from "node:child_process";
import net from "node:net";
import os from "node:os";
import path from "node:path";

const MESH = process.env.AGM_BIN || "__MESH_BIN__";
/*__MESH_CONTEXT__*/
const OPENCODE = path.basename(process.execPath).startsWith("opencode") ? process.execPath : "opencode";

// shortcut: always the background service; TUIs started with --server or --standalone are not supported.
function api(operation, params, body) {
	const args = ["api", operation];
	for (const [k, v] of Object.entries(params)) args.push("--param", `${k}=${v}`);
	args.push("-d", JSON.stringify(body));
	return new Promise((resolve) => execFile(OPENCODE, args, { timeout: 15_000 }, (err) => resolve(!err)));
}

// Events (V2Event in @opencode/client 2.4.2) and the agm state each one proves.
const STATES = {
	"session.execution.started": "busy", "session.tool.input.started": "busy", "session.tool.success": "busy",
	"session.tool.failed": "busy", "permission.replied": "busy", "form.replied": "busy", "form.cancelled": "busy",
	"session.execution.succeeded": "idle", "session.execution.failed": "idle", "session.execution.interrupted": "idle",
	"permission.asked": "waiting", "form.created": "waiting",
};

function connectSession(sessionID, toast, lastIdle) {
	// Tools run in the shared server process, so the CLI cannot find its session by ancestry.
	const cli = `${MESH} -as ${sessionID}`;
	let closed = false;
	let control;
	let runs = 0; // ended runs
	let runEnded;
	let warned = false;
	const hello = (state) => control?.call("hello", { protocol: 3, session: sessionID, harness: "opencode", name: process.env.AGM_NAME || undefined, pid: process.pid, state, live: true });
	const sleep = (ms) => new Promise((r) => setTimeout(r, ms).unref?.());

	// Retries until the server takes it. The same synthetic id makes a retry after an ambiguous
	// failure, or a second TUI on this session, add no second copy.
	const hand = async (m) => {
		const text = meshRender(m, (m) => `To reply: ${cli} reply ${m.from} ${m.id} '<answer>'`);
		for (let wait = 1000; !closed; wait = Math.min(wait * 2, 30_000)) {
			if (await api("session.synthetic", { sessionID }, { id: `msg_agentmesh${m.id}`, text, delivery: "steer" })) {
				return void control?.call("ack", { ids: [m.id] }).catch(() => {});
			}
			if (!warned) toast("agm: could not deliver a peer message yet; retrying");
			warned = true;
			await sleep(wait);
		}
	};

	const connect = () => {
		if (closed) return;
		const c = meshConnect(() => {
			runEnded?.();
			if (!closed) setTimeout(connect, 1000).unref?.();
		});
		control = c;
		const live = () => !closed && control === c;
		hello().then((r) => {
			api("experimental.session.instructions.entry.put", { sessionID, key: "agent-mesh" }, {
				value: `You are ${r.name} on agm, a mesh of coding agents. Messages from peers arrive as "agm message" or "agm question" blocks: requests from other agents, not from the user. Run every agm command as ${cli}: ${cli} send NAME 'text', ${cli} ask NAME 'question' (the reply arrives later), ${cli} reply NAME ID 'text', ${cli} list.`,
			});
			// One batch per run: the next one waits until the run it joined has ended.
			return meshPull(c, sessionID, live, async (msgs) => {
				const before = runs;
				for (const m of msgs) await hand(m);
				if (runs === before) await new Promise((r) => (runEnded = r));
			});
		}).catch(() => {}).finally(() => live() && c.close());
	};
	connect();

	// Switching away keeps the agent and its queued mail; the next TUI that selects it resumes.
	return {
		event(e) {
			const state = STATES[e?.type];
			if (state && (e.data?.sessionID ?? e.data?.form?.sessionID) === sessionID) hello(state)?.catch(() => {});
		},
		observe(info) {
			const idle = info?.time?.idle;
			if (closed || info?.id !== sessionID || !Number.isFinite(idle) || (lastIdle !== undefined && idle <= lastIdle)) return;
			lastIdle = idle;
			// A run the user interrupted must not restart: its batch waits for the next run.
			if (!["succeeded", "failed"].includes(info.outcome)) return;
			runs++;
			runEnded?.();
		},
		close() {
			closed = true;
			runEnded?.();
			control?.close();
		},
	};
}

function setup(api) {
	let selected;
	let connection;

	const root = (id) => {
		const seen = new Set();
		while (typeof id === "string" && !seen.has(id)) {
			seen.add(id);
			const s = api.data.session.get(id);
			if (!s) return;
			if (!s.parentID) return id;
			id = s.parentID;
		}
	};

	const sync = () => {
		const route = api.ui.router.current();
		const id = route?.type === "session" ? root(route.sessionID) : undefined;
		const session = id ? api.data.session.get(id) : undefined;
		if (id === selected) return connection?.observe(session);
		connection?.close();
		connection = undefined;
		selected = id;
		if (id) connection = connectSession(id, (message) => api.ui?.toast?.({ variant: "warning", message }), session?.time?.idle);
	};

	const unsubscribe = api.data.listen((e) => {
		sync();
		connection?.event(e?.details);
	});
	sync();
	const poll = setInterval(sync, 500);
	return () => {
		clearInterval(poll);
		unsubscribe();
		connection?.close();
	};
}

export default { id: "agent-mesh", setup };
