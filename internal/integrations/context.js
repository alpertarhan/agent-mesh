// Shared by the pi/omp extension and the opencode plugin; embedded into both at install.
import { spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";

const SOCKET = path.resolve(process.env.AGM_SOCKET || path.join(os.homedir(), ".agent-mesh", "agm.sock"));
// What a shell runs: on Windows agm is called through PATH, as bash and PowerShell quote a path differently.
const SHELL_MESH = process.platform === "win32" ? "agm" : MESH;
let meshStarted = false; // one daemon start per outage
let daemonExit; // why a daemon started here is not serving: it could not run, or how it ended

// The daemon's rule for its directory: this user's, and closed to everyone else. A missing
// one is left to the daemon, which makes it 0700.
function untrustedDir() {
	const dir = path.dirname(SOCKET);
	if (process.platform === "win32") // no owner or mode to read there: only the default directory, which the daemon makes private
		return dir.toLowerCase() === path.resolve(os.homedir(), ".agent-mesh").toLowerCase()
			? "" : dir + " is not the default socket directory, the only one agm can trust on Windows: unset AGM_SOCKET";
	const st = fs.lstatSync(dir, { throwIfNoEntry: false });
	const uid = process.getuid?.();
	return st && (!st.isDirectory() || (uid !== undefined && st.uid !== uid) || st.mode & 0o077)
		? dir + " must be a directory of this user that no one else can reach" : "";
}

// meshConnect opens one JSON-RPC connection to the daemon. onClose runs once it closes;
// closing it also closes the connection set as its linked one.
function meshConnect(onClose) {
	const s = net.createConnection(SOCKET);
	s.setEncoding("utf8"); // a character split across chunks stays whole
	const pending = new Map();
	let buf = "";
	let n = 0;
	const fail = (err) => {
		for (const p of pending.values()) p.reject(err);
		pending.clear();
	};
	s.on("connect", () => (meshStarted = false, daemonExit = undefined));
	s.on("data", (d) => {
		buf += d;
		for (let i; (i = buf.indexOf("\n")) >= 0; buf = buf.slice(i + 1)) {
			let f;
			try {
				f = JSON.parse(buf.slice(0, i));
			} catch {}
			// Not JSON-RPC 2.0: another program or an older agm holds the socket.
			if (f?.jsonrpc !== "2.0") {
				fail(Object.assign(new Error("not an agm protocol 3 daemon"), { code: 5, foreign: true }));
				return void s.destroy();
			}
			// A line the daemon could not read is answered with a null id: it was the oldest
			// pending request, since a connection's requests are answered in order.
			const [key, p] = f.id === null ? pending.entries().next().value ?? [] : [f.id, pending.get(f.id)];
			pending.delete(key);
			if (f.error) p?.reject(Object.assign(new Error(f.error.message), { code: f.error.code, data: f.error.data }));
			else p?.resolve(f.result);
		}
	});
	s.on("error", (err) => {
		if (meshStarted || (err.code !== "ENOENT" && err.code !== "ECONNREFUSED")) return;
		meshStarted = true;
		try {
			spawn(MESH, ["daemon"], { cwd: os.homedir(), env: { ...process.env, AGM_SOCKET: SOCKET }, detached: true, stdio: "ignore" })
				.on("error", () => (daemonExit = "could not be run")).on("exit", (code) => code !== 0 && (daemonExit = code ? "exited with status " + code : "was killed")).unref();
		} catch {}
	});
	s.on("close", () => {
		fail(new Error("agm connection closed"));
		conn.linked?.close();
		onClose?.();
	});
	// A daemon that stops answering ends the connection, so callers never hang.
	const call = (method, params, ms = 10_000) =>
		new Promise((resolve, reject) => {
			if (s.destroyed) return reject(new Error("agm connection closed"));
			const id = ++n;
			const timer = setTimeout(() => s.destroy(), ms);
			timer.unref();
			const done = (f) => (v) => (clearTimeout(timer), f(v));
			pending.set(id, { resolve: done(resolve), reject: done(reject) });
			s.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
		});
	// abandon ends every call in flight, so an answer that comes later finds no waiter.
	const conn = { call, abandon: () => fail(new Error("agm connection closed")), close: () => (s.end(), conn.linked?.close()) };
	return conn;
}

// meshSession keeps one agent on the mesh: a live control connection that says hello again
// when params() changes, a blocking inbox that hands each batch to on.take(msgs, live), and
// reconnects that back off to 30 s. A daemon of another protocol stops it, and on.status says why;
// its second argument is true when the text is for the user: a stop, or a daemon it started that is gone.
function meshSession(params, on) {
	let control, retry, sent, name; // sent: the last hello on this connection
	let wait = 1000, stopped = false;
	const hello = (c, first) => {
		let cwd;
		try {
			cwd = process.cwd();
			const n = new TextEncoder().encode(cwd).length;
			let ok = n > 0 && n <= 4096;
			for (let i = 0; ok && i < cwd.length; i++) {
				const cp = cwd.charCodeAt(i);
				if (cp <= 31 || cp === 127 || (cp >= 0x80 && cp <= 0x9f)) ok = false;
			}
			if (!ok) cwd = undefined;
		} catch { cwd = undefined; }
		const p = { protocol: 3, ...params(), live: true, ...(cwd && { cwd }) };
		const key = JSON.stringify(p);
		if (key === sent) return Promise.resolve();
		sent = key;
		return c.call("hello", p).then((r) => {
			if (first || name !== r.name) {
				name = r.name;
				on.named(name, first);
			}
		}, (e) => {
			sent = undefined;
			throw e;
		});
	};
	const connect = () => {
		const refused = untrustedDir();
		if (refused) {
			stopped = true;
			return on.status("agm · " + refused, true);
		}
		const c = (control = meshConnect(() => {
			if (control !== c) return;
			control = sent = undefined;
			on.closed?.();
			if (stopped) return;
			on.status("agm · reconnecting" + (daemonExit ? "; the daemon it started " + daemonExit + ": run agm daemon to see why" : ""), !!daemonExit);
			retry = setTimeout(connect, wait);
			wait = Math.min(wait * 2, 30_000);
		}));
		const live = () => !stopped && control === c && !c.resetting;
		hello(c, true).then(() => {
			wait = 1000;
			if (live()) return meshPull(c, params().session, live, on.take);
		}).catch((e) => {
			if (e.code !== 5) return;
			stopped = true;
			clearTimeout(retry);
			on.status(e.foreign ? `agm · ${SOCKET} is not an agent-mesh daemon: check AGM_SOCKET`
				: `agm · the daemon speaks protocol ${e.data?.protocol}, not 3: run agm install, then restart this session`, true);
		}).finally(() => control === c && c.close());
	};
	connect();
	return {
		connected: () => !!control,
		call: (method, p) => (control ? control.call(method, p) : Promise.reject(new Error("agm is not connected"))),
		update() {
			const c = control;
			if (c) hello(c).catch(() => c.close());
		},
		reset() {
			if (!control || control.resetting) return;
			control.resetting = true; // stop delivery now; the close callback owns the reconnect
			control.close();
		},
		// last(c) may write a final request; the connection closes once it is answered.
		stop(last) {
			stopped = true;
			clearTimeout(retry);
			const c = control;
			control = undefined;
			if (c) {
				// Answers still in flight belong to the session that ends: they must not reach its callbacks.
				c.abandon();
				Promise.resolve(last?.(c)).catch(() => {}).finally(() => c.close());
			}
		},
	};
}

// meshPull keeps a blocking inbox open for control's session and hands each batch to take,
// which resolves once the next batch may come. Closing control closes the inbox, and that
// returns the unacked mail.
async function meshPull(control, session, live, take) {
	const inbox = (control.linked = meshConnect());
	try {
		await inbox.call("hello", { protocol: 3, session });
		while (live()) {
			const { messages } = await inbox.call("inbox", { wait_ms: 3_000_000 }, 3_010_000);
			if (live()) await (messages.length ? take(messages, live) : new Promise((r) => setTimeout(r, 1000)));
		}
	} finally {
		inbox.close();
	}
}

// meshRender shows one message as docs/protocol.md specifies; reply(m) is a question's last line.
function meshRender(m, reply) {
	const head = `agm ${m.ask ? "question" : "message"} ${m.id} from ${m.from}${m.reply_to ? `, in reply to ${m.reply_to}` : ""}:\n  `;
	const text = head + m.body.replaceAll("\n", "\n  ") + "\n";
	if (!m.ask) return text;
	return text + (m.id.length === 16 ? "Legacy ID: verify the sender's current name before using send." : reply(m)) + "\n";
}
