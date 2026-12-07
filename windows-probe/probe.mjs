// Measurement for issue #112, part 3: the adapters on Windows. Prints numbers, is no test, and
// leaves its daemon to the step after it.
// argv: kill | exit | bodies | child-kill | child-exit, then the agm binary.
import { execFileSync } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import net from "node:net"

const [mode, AGM] = process.argv.slice(2);
const agm = (...args) => execFileSync(AGM, args, { encoding: "utf8", env: { ...process.env, AGM_NAME: "probe-cli" } }); // the CLI's own name, whatever the stand-ins use
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(what, fn) {
	const t0 = Date.now();
	for (const end = t0 + 30_000; Date.now() < end; await sleep(100)) if (await fn()) return Date.now() - t0;
	throw new Error(`timed out waiting for ${what}`);
}
const line = (name) => agm("list", "--all").split("\n").find((l) => l.startsWith(name + " ")) || "";
const offline = (name) => line(name).endsWith(" offline");

// omp's extension with a stand-in for its host. It starts the daemon when the socket is missing.
async function omp(session) {
	const { default: ext } = await import(pathToFileURL(join(homedir(), ".omp/agent/extensions/agent-mesh.ts")).href);
	const h = {}, cards = [], statuses = [];
	let tool;
	const ctx = { hasUI: true, isIdle: () => true, sessionManager: { getSessionId: () => session }, ui: { setStatus: (_k, t) => statuses.push(t) } };
	ext({
		on: (e, f) => (h[e] = f),
		registerTool: (t) => (tool = t),
		getActiveTools: () => ["agent_mesh"],
		sendMessage: (m) => cards.push(m),
		getSessionName: () => session,
	});
	h.session_start({}, ctx);
	await until(`${session} registered`, () => statuses.includes("agm · " + session));
	return { ctx, cards, tool, st: statuses, h };
}

// OpenCode's plugin with a stand-in for its host.
async function opencode(session) {
	const { default: plugin } = await import(pathToFileURL(join(homedir(), ".config/opencode/agent-mesh/tui.js")).href);
	const steers = [], puts = [];
	let idle = 0; // the session's last idle time, as the host reports it: moving it on ends the run a steer started
	process.env.AGM_NAME = session;
	plugin.setup({
		client: {
			session: { synthetic: async (r) => steers.push(r) },
			experimental: { session: { instructions: { entry: { put: async (r) => puts.push(r) } } } },
		},
		ui: { router: { current: () => ({ type: "session", sessionID: session }) }, toast: { show: () => {} } },
		data: { session: { get: () => ({ id: session, time: { idle }, outcome: "succeeded" }) }, listen: () => () => {} },
	});
	await until(`${session} registered`, () => puts.length === 1);
	return { steers, endRun: () => (idle = Date.now()) };
}

// One JSON-RPC connection to the daemon, as docs/protocol.md describes it.
function rpc(sock) {
	return new Promise((ok, no) => {
		const s = net.createConnection(sock), pending = new Map();
		let buf = Buffer.alloc(0), id = 0;
		s.on("error", no);
		s.on("data", (d) => {
			buf = Buffer.concat([buf, d]);
			for (let i; (i = buf.indexOf(10)) >= 0;) {
				const m = JSON.parse(buf.subarray(0, i));
				buf = buf.subarray(i + 1);
				const p = pending.get(m.id);
				pending.delete(m.id);
				p?.(m);
			}
		});
		s.on("connect", () => ok({
			call: (method, params) => new Promise((res, rej) => {
				const n = ++id;
				pending.set(n, (m) => (m.error ? rej(new Error(m.error.message)) : res(m.result)));
				s.write(JSON.stringify({ jsonrpc: "2.0", id: n, method, params }) + "\n");
			}),
			close: () => s.end(),
		}));
	});
}

console.log(`${mode}: Bun ${Bun.version} on ${process.platform} ${process.arch}, pid ${process.pid}`);

if (mode === "child-kill" || mode === "child-exit") {
	await omp("probe-omp-a");
	console.log("registered");
	if (mode === "child-exit") process.exit(0);
	setInterval(() => {}, 1000); // stays until it is ended from outside
}

if (mode === "kill" || mode === "exit") {
	// A fresh profile, and no CLI call before the child reports its registration: a CLI call with no
	// socket starts a daemon itself, and the one measured here must be the one the extension started.
	const child = Bun.spawn([process.execPath, process.argv[1], "child-" + mode, AGM], { stdout: "pipe", stderr: "inherit" });
	const out = child.stdout.getReader();
	let said = "";
	for (const dec = new TextDecoder(); !/^registered$/m.test(said);) {
		const { value, done } = await out.read();
		if (done) throw new Error(`the child ended before it registered: ${said}`);
		said += dec.decode(value);
	}
	const t0 = Date.now();
	if (mode === "kill") child.kill("SIGKILL");
	const code = await child.exited;
	const answered = agm("list", "--all"); // throws if the daemon does not answer
	const t1 = Date.now();
	console.log(`${mode}: bun ${child.pid} (exit code ${code}) ended; agm list --all answered ${t1 - t0} ms later:`);
	console.log(answered.trim().split("\n").map((l) => "  " + l).join("\n"));
	const off = await until("probe-omp-a offline", () => offline("probe-omp-a"));
	console.log(`${mode}: probe-omp-a listed offline about ${t1 - t0 + off} ms after the end`);
	const oc = await opencode("probe-oc");
	// A sender of its own: a CLI call with no session binds to the agent holding an ancestor's pid, which is the stand-in itself here.
	const c = await rpc(join(homedir(), ".agent-mesh", "agm.sock"));
	await c.call("hello", { protocol: 3, session: "probe-cli", harness: "probe", name: "probe-cli" });
	c.close();
	agm("-as", "probe-cli", "send", "probe-oc", "sent after the parent's end");
	await until("probe-oc mail", () => oc.steers.length === 1);
	console.log(`${mode}: opencode registered and received agm send ${Date.now() - t0} ms after the end: ${JSON.stringify(oc.steers[0].text)}`);
	process.exit(0);
}

// The part 1 bodies, each sent through omp's agent_mesh tool: a JSON-RPC call, no shell.
const bodies = ["/review done", "C:\\work\\a b", 'a "quoted" word', "ağ üç şık", "$HOME and $(echo x)", "--file=/x", "`"];
const A = await omp("probe-omp-a");
const B = await omp("probe-omp-b");
const oc = await opencode("probe-oc");
const hex = (s) => Buffer.from(s, "utf8").toString("hex");
const verdict = (got, want) => (got === want ? "intact" : `DIFFERS: got ${hex(got)}, want ${hex(want)}`);
const shown = (id, body) => `agm message ${id} from probe-omp-a:\n  ${body.replaceAll("\n", "\n  ")}\n`;
const got = { sink: [], omp: [], opencode: [] };
let failure;
// The exact bodies, read from the daemon as JSON with no adapter or CLI in the way.
const c = await rpc(join(homedir(), ".agent-mesh", "agm.sock"));
await c.call("hello", { protocol: 3, session: "probe-sink", harness: "probe", name: "probe-sink" });
try {
for (const body of bodies) {
	for (const [to, via] of [["probe-sink", "sink"], ["probe-omp-b", "omp"], ["probe-oc", "opencode"]]) {
		const { details } = await A.tool.execute("probe", { action: "send", to, body }, undefined, undefined, A.ctx);
		if (via === "omp") {
			await until("omp card", () => B.cards.length > got.omp.length);
			got.omp.push([details.id, B.cards[got.omp.length].content]);
			B.h.message_end({ message: B.cards[got.omp.length - 1] }, B.ctx); // the host persisted the batch
			B.h.turn_end({}); // and ended the turn, which acks it: omp pulls the next batch from here
		}
		if (via === "opencode") {
			await until("opencode steer", () => oc.steers.length > got.opencode.length);
			got.opencode.push([details.id, oc.steers[got.opencode.length].text]);
			oc.endRun(); // the plugin takes one batch per run and waits for the run to end
		}
		if (via === "sink") got.sink.push([details.id]);
	}
}
} catch (e) {
	failure = e.message;
	console.log(`${mode}: ${failure}; list: ${agm("list", "--all").trim().split("\n").join(" | ")}; cards: omp-a ${A.cards.length}, omp-b ${B.cards.length}, opencode ${oc.steers.length}; omp-b statuses ${JSON.stringify(B.st)}`);
}
const { messages } = await c.call("inbox", {});
c.close();
console.log(`${mode}: ${messages.length} of ${bodies.length} bodies in probe-sink's inbox`);
console.log("body | utf8 bytes | raw inbox body | omp card text | opencode steer text");
bodies.forEach((body, i) => {
	const cell = (delivered) => (delivered ? verdict(delivered[1], shown(delivered[0], body)) : "not delivered");
	console.log([JSON.stringify(body), Buffer.byteLength(body), messages[i] ? verdict(messages[i].body, body) : "not delivered", cell(got.omp[i]), cell(got.opencode[i])].join(" | "));
});
process.exit(0);
