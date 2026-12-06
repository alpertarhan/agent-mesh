// Checks the opencode plugin's host quirks against the real daemon, with a stand-in for the
// client opencode gives a plugin. Run by TestAdapterScripts: node opencode_check.mjs <tui.js>
import assert from "node:assert/strict";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import vm from "node:vm";

console.log("home " + os.homedir());
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(what, fn) {
	for (const end = Date.now() + 4000; Date.now() < end; await sleep(20)) if (await fn()) return;
	assert.fail(`timed out waiting for ${what}`);
}
function rpc() {
	const s = net.createConnection(process.env.AGM_SOCKET);
	s.setEncoding("utf8");
	const waiting = new Map();
	let buf = "";
	let n = 0;
	s.on("data", (d) => {
		buf += d;
		for (let i; (i = buf.indexOf("\n")) >= 0; buf = buf.slice(i + 1)) {
			const f = JSON.parse(buf.slice(0, i));
			waiting.get(f.id)[f.error ? "reject" : "resolve"](f.error ?? f.result);
		}
	});
	const call = (method, params = {}) => new Promise((resolve, reject) => {
		waiting.set(++n, { resolve, reject });
		s.write(JSON.stringify({ jsonrpc: "2.0", id: n, method, params }) + "\n");
	});
	return { call, close: () => s.end() };
}
const bob = rpc();
await bob.call("hello", { protocol: 3, session: "bob-session", harness: "test", name: "bob", live: true });
const agent = async (name) => (await bob.call("list")).agents.find((a) => a.name === name);
const acked = () => sockets.flatMap((s) => s.acks ?? []);
// The daemon's mailbox for a session. Truthful only once the plugin's pull connection, which
// leases what it holds, is gone.
async function mailbox(session) {
	const r = rpc();
	await r.call("hello", { protocol: 3, session });
	const { messages } = await r.call("inbox");
	r.close();
	return messages;
}

// The stand-in plugin client: each call waits for the check to answer it.
const calls = [];
const call = (op) => (body) => new Promise((resolve, reject) => calls.push({ op, body, answer: (ok) => (ok ? resolve() : reject(new Error("busy"))) }));
const client = {
	session: { synthetic: call("session.synthetic") },
	experimental: { session: { instructions: { entry: { put: call("experimental.session.instructions.entry.put") } } } },
};
const toasts = [];
const controls = []; // the plugin's control connections, and the hellos each wrote
const sockets = []; // every connection the plugin asked for, with the ids each acked
const tap = {
	...net,
	createConnection(...a) {
		const s = net.createConnection(...a);
		sockets.push(s);
		s.done = new Promise((r) => s.once("close", r));
		const write = s.write.bind(s);
		s.write = (chunk, ...rest) => {
			if (chunk.includes('"live":true')) {
				if (!controls.includes(s)) controls.push(s);
				s.hellos = (s.hellos ?? 0) + 1;
				s.session = /"session":"([^"]+)"/.exec(chunk)[1];
			}
			if (chunk.includes('"method":"ack"')) (s.acks ??= []).push(...JSON.parse(chunk).params.ids);
			return write(chunk, ...rest);
		};
		return s;
	},
};
const context = vm.createContext({
	process: { env: { AGM_SOCKET: process.env.AGM_SOCKET, AGM_NAME: "coder" }, execPath: "node", pid: process.pid },
	net: tap, os, path, fs, console, setTimeout, clearTimeout, setInterval, clearInterval,
	// The opencode CLI reaches only the background service, never a --standalone TUI's server,
	// and starts that service when it is not running.
	execFile: () => assert.fail("ran a subprocess"),
	execFileSync: () => assert.fail("ran a subprocess"),
	spawn: () => assert.fail("started a daemon"),
});
vm.runInContext(fs.readFileSync(process.argv[2], "utf8").replace(/^import .*;$/gm, "").replace(/^export default .*$/m, ""), context);
const connect = (id, info = { time: { idle: 1 } }) => vm.runInContext("connectSession", context)(client, id, (t) => toasts.push(t), info);
const synthetic = () => calls.filter((c) => c.op === "session.synthetic");

const s = connect("oc-1");
await until("registered", async () => (await agent("coder"))?.harness === "opencode");
// Tools run in the shared server process: every command in the instruction carries -as.
await until("instruction", () => calls.some((c) => c.op === "experimental.session.instructions.entry.put"));
const { sessionID, key, value: note } = calls.find((c) => c.op === "experimental.session.instructions.entry.put").body;
assert.deepEqual([sessionID, key], ["oc-1", "agent-mesh"]);
assert.match(note, /^You are coder on agm/);
assert.match(note, /Run agm as \/nonexistent\/agm -as oc-1 with send .*, ask .*, reply .*, or list\.$/);
assert.ok(Buffer.byteLength(note) - "/nonexistent/agm -as oc-1".length <= 450, note); // 600 with a 150-byte command
calls.find((c) => c.op === "experimental.session.instructions.entry.put").answer(true);

// Server events set the state; another session's events do not.
const rows = [["session.execution.started", "busy"], ["permission.asked", "waiting"], ["permission.replied", "busy"], ["form.created", "waiting"],
	["session.execution.succeeded", "idle"], ["session.execution.started", "busy"], ["session.execution.interrupted", "idle"]];
for (const [type, state] of rows) {
	s.event({ type, data: type === "form.created" ? { form: { sessionID: "oc-1" } } : { sessionID: "oc-1" } });
	await until(state, async () => (await agent("coder")).state === state);
}
s.event({ type: "session.execution.started", data: { sessionID: "oc-other" } });
const sentHellos = controls[0].hellos;
s.event({ type: "session.execution.succeeded", data: { sessionID: "oc-1" } });
await sleep(100);
assert.equal((await agent("coder")).state, "idle");
assert.equal(controls[0].hellos, sentHellos, "an unchanged state sent another hello");

// A failed synthetic call is retried with the same id, so a retry adds no second copy; the
// message is acked only once the server took it.
const q = await bob.call("send", { to: "coder", body: "review?", ask: true });
await until("synthetic", () => synthetic().length === 1);
const first = synthetic()[0];
assert.equal(first.body.id, `msg_agentmesh${q.id}`);
assert.deepEqual([first.body.sessionID, first.body.delivery], ["oc-1", "steer"]);
assert.equal(first.body.text, `agm question ${q.id} from bob:\n  review?\nTo reply: /nonexistent/agm -as oc-1 reply bob ${q.id} '<answer>'\n`);
first.answer(false);
await until("retry", () => synthetic().length === 2);
assert.equal(synthetic()[1].body.id, first.body.id);
assert.equal(toasts.length, 1);
synthetic()[1].answer(true);

// One batch per run: the next message waits until the run ends, and an interrupted run does not count.
const later = await bob.call("send", { to: "coder", body: "later" });
await sleep(300);
assert.equal(synthetic().length, 2, "a second batch arrived before the run ended");
s.observe({ id: "oc-1", time: { idle: 2 }, outcome: "interrupted" });
await sleep(300);
assert.equal(synthetic().length, 2, "an interrupted run restarted delivery");
s.observe({ id: "oc-1", time: { idle: 3 }, outcome: "succeeded" });
await until("later", () => synthetic().length === 3);
assert.equal(synthetic()[2].body.id, `msg_agentmesh${later.id}`);

// Switching away before the server took it leaves the message queued for the session.
s.close();
await sleep(200);
const c = rpc();
await c.call("hello", { protocol: 3, session: "oc-1" });
assert.deepEqual((await c.call("inbox")).messages.map((m) => m.body), ["later"]);
c.close();

// A session selected while busy registers busy. A reconnect during a hand's backoff leaves
// the message to the new connection's pull: one hand per id, no second retry loop.
const s2 = connect("oc-2", { time: { busy: 5, idle: 3 } });
await until("oc-2 busy", async () => (await agent("coder-2"))?.state === "busy");
const x = await bob.call("send", { to: "coder-2", body: "across a reconnect" });
const forX = () => synthetic().filter((c) => c.body.id === `msg_agentmesh${x.id}`);
await until("x handed", () => forX().length === 1);
forX()[0].answer(false);
await sleep(100);
const had = controls.length;
controls.at(-1).destroy();
await until("x handed by the new connection", () => forX().length === 2);
await sleep(2500); // past the old hand's backoff
assert.equal(controls.length, had + 1, "one drop opened more than one control connection");
assert.equal(forX().length, 2, "the old hand kept retrying after the reconnect");
forX()[1].answer(true);
await until("x acked on the wire", () => acked().includes(x.id));
s2.close();
await Promise.race([Promise.all(sockets.map((s) => s.done)), sleep(2000)]); // an open one shows below
assert.deepEqual(await mailbox("oc-2"), [], "an acked message is still queued");

// setup registers the root of the selected session, follows the route, and stops cleanly.
const sessions = { "oc-root": {}, fork: { parentID: "oc-root" } };
let route;
const api = { client, ui: { router: { current: () => route }, toast: { show: (t) => toasts.push(t) } }, data: { session: { get: (id) => sessions[id] }, listen: () => () => {} } };
route = { type: "session", sessionID: "fork" };
const dispose = vm.runInContext("setup", context)(api);
await until("the fork's root registers", () => controls.at(-1)?.session === "oc-root");
const chosen = controls.at(-1);

// Through setup, a failed synthetic call retries in place and warns once with the TUI's toast.
const puts = () => calls.filter((c) => c.op === "experimental.session.instructions.entry.put" && c.body.sessionID === "oc-root");
await until("the root's instruction", () => puts().length === 1);
const rootName = /^You are (\S+) on agm/.exec(puts()[0].body.value)[1];
const rq = await bob.call("send", { to: rootName, body: "retry through setup", ask: true });
const forRq = () => synthetic().filter((c) => c.body.id === "msg_agentmesh" + rq.id);
await until("synthetic via setup", () => forRq().length === 1);
forRq()[0].answer(false);
await until("retry via setup", () => forRq().length === 2);
assert.deepEqual(JSON.stringify(toasts.at(-1)), JSON.stringify({ variant: "warning", message: "agm: could not deliver a peer message yet; retrying" }));
forRq()[1].answer(true);
route = { type: "home" };
await chosen.done;
route = { type: "session", sessionID: "fork" };
await until("selected again", () => controls.at(-1) !== chosen && controls.at(-1)?.session === "oc-root");
dispose();
await controls.at(-1).done;

// A cycle of parentIDs selects nothing instead of hanging root().
Object.assign(sessions, { a: { parentID: "b" }, b: { parentID: "a" } });
route = { type: "session", sessionID: "a" };
const before = controls.length;
vm.runInContext("setup", context)(api)();
assert.equal(controls.length, before, "a cyclic session was registered");

// A socket that does not answer JSON-RPC 2.0 stops the plugin with a toast instead of re-dialing.
const odd = path.join(path.dirname(process.env.AGM_SOCKET), "odd.sock");
let dials = 0;
const server = net.createServer((sock) => (dials++, sock.on("data", () => sock.write("OK 0.x\n")))).listen(odd);
await new Promise((r) => server.once("listening", r));
const load = (over) => {
	const c = vm.createContext({ ...context, ...over });
	vm.runInContext(fs.readFileSync(process.argv[2], "utf8").replace(/^import .*;$/gm, "").replace(/^export default .*$/m, ""), c);
	return c;
};
const oddCtx = load({ process: { ...context.process, env: { AGM_SOCKET: odd } } });
const stopped = vm.runInContext("connectSession", oddCtx)(client, "oc-odd", (t) => toasts.push(t));
await until("incompatible toast", () => toasts.at(-1) === `agm · ${odd} is not an agent-mesh daemon: check AGM_SOCKET`);
await sleep(1500);
assert.equal(dials, 1, "re-dialed a daemon of another protocol");
stopped.close();
server.close();

// A daemon that comes and goes; flaky() runs the plugin against it, its waits shortened by scale.
const fake = (file, answerInbox) => {
	const conns = new Set();
	const stats = { hello: 0, inbox: 0 };
	let srv;
	return {
		stats,
		up: () => new Promise((r) => (srv = net.createServer((sock) => {
			conns.add(sock.on("error", () => {}).on("close", () => conns.delete(sock)));
			sock.setEncoding("utf8").on("data", (d) => d.split("\n").filter(Boolean).forEach((l) => {
				const q = JSON.parse(l);
				stats[q.method]++;
				if (q.method === "inbox" && !answerInbox) return;
				sock.write(JSON.stringify({ jsonrpc: "2.0", id: q.id, result: q.method === "hello" ? { name: "fake" } : { messages: [] } }) + "\n");
			}));
		}).listen(file, r))),
		down: () => (srv.close(), conns.forEach((c) => c.destroy())),
	};
};
const flaky = (file, scale = 1) => {
	const spawned = [];
	const delays = [];
	const c = load({
		process: { ...context.process, env: { AGM_SOCKET: file } },
		spawn: () => (spawned.push(1), { on() { return this; }, unref() {} }),
		// The call timeouts stay real; every other wait is recorded and shortened.
		setTimeout: (f, ms) => (ms === 10_000 || ms === 3_010_000 ? setTimeout(f, ms) : (delays.push(ms), setTimeout(f, ms / scale))),
	});
	return { delays, spawned, conn: vm.runInContext("connectSession", c)(client, "oc-flaky", () => {}) };
};
const dir = path.dirname(process.env.AGM_SOCKET);

// An empty inbox is polled about once a second, not in a loop.
const quiet = fake(path.join(dir, "quiet.sock"), true);
await quiet.up();
const polled = flaky(path.join(dir, "quiet.sock"));
await sleep(1300);
assert.ok(quiet.stats.inbox >= 1 && quiet.stats.inbox <= 3, `an empty inbox was polled ${quiet.stats.inbox} times in 1.3 s`);
polled.conn.close();
quiet.down();

// The reconnect backoff doubles to 30 s and restarts after a good connect; one outage starts one daemon.
const gone = path.join(dir, "gone.sock");
const outage = flaky(gone, 100);
await until("backoff to the cap", () => outage.delays.length >= 8);
assert.deepEqual(outage.delays.slice(0, 8), [1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000]);
assert.equal(outage.spawned.length, 1, "one outage started more than one daemon");
const back = fake(gone);
await back.up();
await until("reconnected", () => back.stats.hello >= 2);
const seen = outage.delays.length;
back.down();
await until("retry after the drop", () => outage.delays.length > seen);
assert.equal(outage.delays[seen], 1000, "the backoff did not restart after a good connect");
await until("a daemon for the second outage", () => outage.spawned.length === 2);
outage.conn.close();

// A socket in a directory others can reach is refused before any dial or daemon start.
const shared = path.join(dir, "shared");
fs.mkdirSync(shared, { recursive: true });
fs.chmodSync(shared, 0o755);
const started = [];
const loose = load({ process: { ...context.process, env: { AGM_SOCKET: path.join(shared, "agm.sock") } }, spawn: () => (started.push(1), { on() { return this; }, unref() {} }) });
const dialed = sockets.length;
const refused = vm.runInContext("connectSession", loose)(client, "oc-shared", (t) => toasts.push(t));
await until("refused", () => toasts.at(-1) === "agm · " + shared + " must be a directory of this user that no one else can reach");
await sleep(1200); // past a first retry
assert.equal(sockets.length, dialed, "dialed a socket in a shared directory");
assert.equal(started.length, 0, "started a daemon for a shared directory");
refused.close();
bob.close();
console.log("opencode plugin: ok");
