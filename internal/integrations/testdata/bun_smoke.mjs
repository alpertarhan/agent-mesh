// Smoke test for omp and OpenCode under Bun on Windows. Run by the Windows job after agm install
// rendered both into a temporary profile: each adapter loads, starts or reaches the daemon at
// its default path, registers, receives one message sent with the CLI, and acks it.
// argv[2] is the agm binary. Checked here with stand-ins for the hosts, not the hosts themselves.
// Run from a clean environment, as the Windows job does: agm takes its own identity from harness
// variables around it, such as PI_SESSION_ID, so inside an agent session agm send fails with
// "no agent matches this session".
import { execFileSync } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const AGM = process.argv[2];
const agm = (...args) => execFileSync(AGM, args, { encoding: "utf8" });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(what, fn) {
	for (const end = Date.now() + 20_000; Date.now() < end; await sleep(100)) if (fn()) return;
	throw new Error(`timed out waiting for ${what}`);
}
// Offline means the daemon has seen the adapter's connections close and returned what they leased,
// so the inbox below is truthful: the CLI prints mail and acks it, so an unacked message shows.
const offline = (name) => agm("list", "--all").split("\n").some((l) => l.startsWith(name + " ") && l.endsWith(" offline"));
const acked = (session) => agm("-as", session, "inbox") === "";
const settle = () => new Promise((r) => setImmediate(r));
const home = homedir();

// omp: the extension starts the daemon itself when the socket is missing.
const ompSession = "smoke-omp";
const { default: omp } = await import(pathToFileURL(join(home, ".omp/agent/extensions/agent-mesh.ts")).href);
const h = {}, cards = [], statuses = [];
const ctx = { hasUI: true, isIdle: () => true, sessionManager: { getSessionId: () => ompSession }, ui: { setStatus: (_k, t) => statuses.push(t) } };
process.env.AGM_NAME = ompSession;
omp({
	on: (e, f) => (h[e] = f),
	registerTool: () => {},
	getActiveTools: () => ["agent_mesh"],
	sendMessage: (m) => cards.push(m),
	getSessionName: () => "",
});
h.session_start({}, ctx);
await until("omp registered", () => statuses.includes("agm · " + ompSession));
agm("send", ompSession, "hello over the default socket");
await until("omp mail", () => cards.length === 1);
h.message_end({ message: cards[0] }, ctx);
h.turn_end({});
h.session_shutdown({}, ctx);
await until("omp offline", () => offline(ompSession));
if (!acked(ompSession)) throw new Error("omp: the message was not acked");

// OpenCode: the plugin reaches the daemon omp started, and acks once the server took the steer.
const ocSession = "smoke-opencode";
const { default: oc } = await import(pathToFileURL(join(home, ".config/opencode/agent-mesh/tui.js")).href);
const steers = [], puts = [];
process.env.AGM_NAME = ocSession;
const dispose = oc.setup({
	client: {
		session: { synthetic: async (r) => steers.push(r) },
		experimental: { session: { instructions: { entry: { put: async (r) => puts.push(r) } } } },
	},
	ui: { router: { current: () => ({ type: "session", sessionID: ocSession }) }, toast: { show: () => {} } },
	data: { session: { get: () => ({}) }, listen: () => () => {} },
});
await until("opencode registered", () => puts.length === 1);
agm("send", ocSession, "a steer over the default socket");
await until("opencode mail", () => steers.length === 1);
await settle();
dispose();
await until("opencode offline", () => offline(ocSession));
if (!acked(ocSession)) throw new Error("opencode: the message was not acked");
console.log(`omp and OpenCode: ok under ${typeof Bun === "undefined" ? "node" : "Bun " + Bun.version}`);
process.exit(0);