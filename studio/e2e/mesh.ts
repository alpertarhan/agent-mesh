import { spawn, type ChildProcess } from "node:child_process";
import { createConnection, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { mkdtempSync, rmSync } from "node:fs";
import { join, resolve } from "node:path";
import { once } from "node:events";
import { createInterface } from "node:readline";

export type Mesh = ReturnType<typeof mesh>;

/** A disposable mesh under a temporary HOME: the test never touches the user's own daemon, socket or config. */
export function mesh() {
	const home = mkdtempSync(join(tmpdir(), "agm-ui-")),
		sock = join(home, "m.sock");
	const bin = resolve(process.env.STUDIO_TEST_AGM ?? "../agm");
	const env = { HOME: home, AGM_SOCKET: sock, PATH: process.env.PATH };
	const children: ChildProcess[] = [];
	const conns: Socket[] = [];
	const start = (args: string[]) => {
		const p = spawn(bin, args, { env, cwd: home, stdio: ["ignore", "pipe", "pipe"] });
		children.push(p);
		return p;
	};
	const peer = async (id: string, name: string, harness: string) => {
		const nc = createConnection(sock);
		conns.push(nc);
		await once(nc, "connect");
		const lines = createInterface({ input: nc })[Symbol.asyncIterator]();
		let seq = 0;
		const rpc = async (op: string, fields: object = {}) => {
			nc.write(JSON.stringify({ id: ++seq, op, ...fields }) + "\n");
			for (;;) {
				const next = await lines.next();
				if (next.done) throw Error("closed");
				const r = JSON.parse(next.value);
				if (r.id !== seq) continue;
				if (r.error) throw Error(r.error.message);
				return r.result;
			}
		};
		await rpc("hello", { session: { id, name, harness }, subscribe: true });
		return rpc;
	};
	return {
		bin,
		env,
		sock,
		start,
		peer,
		async stop() {
			for (const nc of conns) nc.destroy();
			await Promise.all(
				children
					.filter((p) => p.exitCode === null && p.signalCode === null)
					.map(async (p) => {
						const done = once(p, "exit");
						p.kill();
						await done;
					}),
			);
			rmSync(home, { recursive: true, force: true });
		},
	};
}

/** The first line Studio prints is its private URL. */
export async function urlOf(studio: ChildProcess) {
	const lines = createInterface({ input: studio.stdout! });
	const [url] = await once(lines, "line");
	lines.close();
	return String(url);
}
