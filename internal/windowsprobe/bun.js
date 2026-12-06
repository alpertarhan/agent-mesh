import net from "node:net";

const [api, path] = process.argv.slice(2);
let reply = "";
let stop;
let closed = false;
const timer = setTimeout(() => finish(new Error("timeout")), 3000);

function finish(error) {
	if (closed) return;
	closed = true;
	clearTimeout(timer);
	stop?.();
	console.log(error ? String(error) : "pong");
	process.exitCode = error ? 1 : 0;
}

function data(chunk) {
	reply += chunk.toString();
	if (reply.includes("\n")) finish(reply === "pong\n" ? null : new Error("wrong reply"));
}

if (api === "node:net") {
	const socket = net.createConnection(path, () => socket.write("ping\n"));
	stop = () => socket.destroy();
	socket.on("data", data).on("error", finish).on("end", () => finish(new Error("EOF before pong")));
} else {
	try {
		await Bun.connect({
			unix: path,
			socket: {
				open(socket) {
					stop = () => socket.terminate();
					if (socket.write("ping\n") !== 5) finish(new Error("short write"));
				},
				data(_socket, chunk) { data(chunk); },
				error(_socket, error) { finish(error); },
				connectError(_socket, error) { finish(error); },
				close() { finish(new Error("closed before pong")); },
			},
		});
	} catch (error) {
		finish(error);
	}
}
