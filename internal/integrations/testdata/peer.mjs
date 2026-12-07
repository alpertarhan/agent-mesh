// The daemon client the checks share: a second agent, bob, and the daemon's view of a mailbox.
import assert from "node:assert/strict";
import net from "node:net";

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export async function until(what, fn, ms = 4000) {
	for (const end = Date.now() + ms; Date.now() < end; await sleep(20)) if (await fn()) return;
	assert.fail(`timed out waiting for ${what}`);
}
export function rpc() {
	const s = net.createConnection(process.env.AGM_SOCKET);
	s.peer = true; // pi_check's socket tap skips it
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
export const bob = rpc();
await bob.call("hello", { protocol: 3, session: "bob-session", harness: "test", name: "bob", live: true });
export const agent = async (name) => (await bob.call("list")).agents.find((a) => a.name === name);
// The bodies queued for a session. Truthful only once the adapter's own connections, which
// lease what they hold, are gone.
export async function mailbox(session) {
	const c = rpc();
	await c.call("hello", { protocol: 3, session });
	const { messages } = await c.call("inbox");
	c.close();
	return messages.map((m) => m.body);
}
