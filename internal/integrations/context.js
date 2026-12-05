// Shared by the pi/omp extension and the opencode plugin; embedded into both at install.
const SOCKET = process.env.AGM_SOCKET || path.join(os.homedir(), ".agent-mesh", "mesh.sock");
let meshStarted = false; // one daemon start per outage

// meshConnect opens one JSON-RPC connection to the daemon. onClose runs once it closes;
// closing it also closes the connection set as its linked one.
function meshConnect(onClose) {
	const s = net.createConnection(SOCKET);
	s.setEncoding("utf8"); // a character split across chunks stays whole
	const pending = new Map();
	let buf = "";
	let n = 0;
	s.on("connect", () => (meshStarted = false));
	s.on("data", (d) => {
		buf += d;
		for (let i; (i = buf.indexOf("\n")) >= 0; buf = buf.slice(i + 1)) {
			let f;
			try {
				f = JSON.parse(buf.slice(0, i));
			} catch {
				continue;
			}
			const p = pending.get(f.id);
			pending.delete(f.id);
			if (f.error) p?.reject(Object.assign(new Error(f.error.message), { code: f.error.code }));
			else p?.resolve(f.result);
		}
	});
	s.on("error", (err) => {
		if (meshStarted || (err.code !== "ENOENT" && err.code !== "ECONNREFUSED")) return;
		meshStarted = true;
		try {
			spawn(MESH, ["daemon"], { detached: true, stdio: "ignore" }).unref();
		} catch {}
	});
	s.on("close", () => {
		for (const p of pending.values()) p.reject(new Error("agm connection closed"));
		pending.clear();
		conn.linked?.close();
		onClose?.();
	});
	// A daemon that stops answering ends the connection, so callers never hang.
	const call = (method, params, ms = 10_000) =>
		new Promise((resolve, reject) => {
			if (s.destroyed) return reject(new Error("agm connection closed"));
			const id = ++n;
			const timer = setTimeout(() => s.destroy(), ms);
			timer.unref?.();
			const done = (f) => (v) => (clearTimeout(timer), f(v));
			pending.set(id, { resolve: done(resolve), reject: done(reject) });
			s.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
		});
	const conn = { call, close: () => (s.end(), conn.linked?.close()) };
	return conn;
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
			if (live()) await (messages.length ? take(messages) : new Promise((r) => setTimeout(r, 1000)));
		}
	} finally {
		inbox.close();
	}
}

// meshRender shows one message as docs/protocol.md specifies; reply(m) is a question's last line.
function meshRender(m, reply) {
	const head = `agm ${m.ask ? "question" : "message"} ${m.id} from ${m.from}${m.reply_to ? `, in reply to ${m.reply_to}` : ""}:\n  `;
	return head + m.body.replaceAll("\n", "\n  ") + "\n" + (m.ask ? reply(m) + "\n" : "");
}
