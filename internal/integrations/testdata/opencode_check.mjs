// Checks the opencode plugin's host quirks against the real daemon, with a stand-in for
// `opencode api`. Run by TestAdapterScripts: node opencode_check.mjs <tui.js>
import assert from "node:assert/strict";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import vm from "node:vm";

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

// The stand-in `opencode api`: each call waits for the check to answer it.
const calls = [];
const toasts = [];
const context = vm.createContext({
	process: { env: { AGM_SOCKET: process.env.AGM_SOCKET, AGM_NAME: "coder" }, execPath: "node", pid: process.pid },
	net, os, path, console, setTimeout, clearTimeout, setInterval, clearInterval,
	execFile: (_bin, args, _opts, cb) => calls.push({ op: args[1], body: JSON.parse(args.at(-1)), answer: (ok) => cb(ok ? null : new Error("busy")) }),
	spawn: () => assert.fail("started a daemon"),
});
vm.runInContext(fs.readFileSync(process.argv[2], "utf8").replace(/^import .*;$/gm, "").replace(/^export default .*$/m, ""), context);
const connect = (id) => vm.runInContext("connectSession", context)(id, (t) => toasts.push(t), 1);
const synthetic = () => calls.filter((c) => c.op === "session.synthetic");

const s = connect("oc-1");
await until("registered", async () => (await agent("coder"))?.harness === "opencode");
// Tools run in the shared server process: every command in the instruction carries -as.
await until("instruction", () => calls.some((c) => c.op === "experimental.session.instructions.entry.put"));
const note = calls.find((c) => c.op === "experimental.session.instructions.entry.put").body.value;
assert.match(note, /^You are coder on agm/);
assert.equal(note.match(/\/nonexistent\/agm -as oc-1 (send|ask|reply|list)/g).length, 4, note);
calls.find((c) => c.op === "experimental.session.instructions.entry.put").answer(true);

// Server events set the state; another session's events do not.
for (const [type, state] of [["session.execution.started", "busy"], ["permission.asked", "waiting"], ["session.execution.succeeded", "idle"]]) {
	s.event({ type, data: { sessionID: "oc-1" } });
	await until(state, async () => (await agent("coder")).state === state);
}
s.event({ type: "session.execution.started", data: { sessionID: "oc-other" } });
await sleep(100);
assert.equal((await agent("coder")).state, "idle");

// A failed synthetic call is retried with the same id, so a retry adds no second copy; the
// message is acked only once the server took it.
const q = await bob.call("send", { to: "coder", body: "review?", ask: true });
await until("synthetic", () => synthetic().length === 1);
const first = synthetic()[0];
assert.equal(first.body.id, `msg_agentmesh${q.id}`);
assert.equal(first.body.delivery, "steer");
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
bob.close();
console.log("opencode plugin: ok");
