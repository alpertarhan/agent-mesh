// Checks the pi/omp extension's host quirks against the real daemon.
// Run by TestAdapterScripts: node pi_check.mjs <agent-mesh.mts> [compaction]
import assert from "node:assert/strict";
import net from "node:net";
import os from "node:os";
import { pathToFileURL } from "node:url";
import { agent, bob, mailbox, rpc, sleep, until as untilFor } from "./peer.mjs";

console.log("home " + os.homedir());
const until = (what, fn) => untilFor(what, fn, 3000);

// The adapter's requests, read off its socket writes.
const requests = [];
let onInbox; // returns true if the fixture answered instead of the daemon
const sockets = new Set(); // the extension's connections, gone before the daemon's mailbox is read
const write = net.Socket.prototype.write;
net.Socket.prototype.write = function (chunk, ...rest) {
	if (typeof chunk === "string" && chunk.startsWith('{"jsonrpc"') && !this.peer) {
		sockets.add(this);
		const sent = chunk.split("\n").filter(Boolean).map((l) => JSON.parse(l));
		for (const r of sent) if (r.method === "hello" && r.params.harness) this.agm = r.params.session;
		requests.push(...sent);
		if (sent[0].method === "inbox" && onInbox?.(this, sent[0].id)) return true;
	}
	if (typeof chunk === "string" && chunk.includes('"live":true') && !this.peer) controls.push(this);
	if (park && typeof chunk === "string" && chunk.includes('"method":"ack"') && !this.peer) return parked.push([this, chunk]);
	return write.call(this, chunk, ...rest);
};
// Answers kept back: those of a connection, until released.
const heldOut = new Set();
const detained = [];
const emit = net.Socket.prototype.emit;
net.Socket.prototype.emit = function (event, ...rest) {
	if (event === "data" && heldOut.has(this)) {
		detained.push([this, rest[0]]);
		return false;
	}
	return emit.call(this, event, ...rest);
};
const releaseAnswers = (s) => {
	heldOut.delete(s);
	for (const [sock, chunk] of detained.splice(0)) {
		if (sock === s) sock.emit("data", chunk);
		else detained.push([sock, chunk]);
	}
};
const controlOf = (session) => [...sockets].reverse().find((s) => s.agm === session);
const controls = []; // the extension's control connections
const parked = []; // acks held back while park is set
let park = false;
const acked = () => requests.filter((r) => r.method === "ack").flatMap((r) => r.params.ids);
const hellos = () => requests.filter((r) => r.method === "hello" && r.params.harness);

const { default: ext } = await import(pathToFileURL(process.argv[2]).href);
const h = {};
const sent = [];
const statuses = [];
let tool;
let toolActive = true;
let refuse = false;
let sessionName = "tester";
let gate;
let sid = "pi-1";
const ctx = { hasUI: true, isIdle: () => true, sessionManager: { getSessionId: () => sid }, ui: { setStatus: (_k, t) => statuses.push(t) } };
const host = {
	on: (e, f) => (h[e] = f),
	registerTool: (t) => (tool = t),
	getActiveTools: () => (toolActive ? ["agent_mesh"] : []),
	sendMessage: (m, o) => {
		if (refuse) {
			refuse = false;
			throw new Error("fixture: host refused the card");
		}
		sent.push({ m, o });
	},
	getSessionName: () => sessionName,
	events: process.argv[3] === "compaction" ? { emit: (_channel, request) => gate?.(request) } : undefined,
};
ext(host);
let me = "tester";
const send = (body, extra) => bob.call("send", { to: me, body, ...extra });
const shown = (id) => sent.filter((x) => x.m.details.ids.includes(id));
const drop = async () => {
	const n = hellos().length;
	controls.at(-1).destroy();
	await until("reconnected", () => hellos().length > n);
	await sleep(200);
};
const persist = (m) => {
	h.message_end({ message: m }, ctx);
	h.turn_end({});
};
const start = async (id) => {
	sid = id;
	h.session_start({}, ctx);
	await until(`${id} connected`, () => statuses.at(-1)?.startsWith("agm · ") && statuses.at(-1) !== "agm · connecting" && hellos().at(-1)?.params.session === id);
};

await start("pi-1");
assert.equal(statuses.at(-1), "agm · tester");
const first = hellos()[0].params;
assert.deepEqual([first.protocol, first.pid, first.live, first.name], [3, process.pid, true, "tester"]);
assert.equal(first.harness, process.argv[4]);
assert.equal(process.env.AGM_AGENT_PID, String(process.pid), "a joined session did not publish its pid");

if (process.argv[3] === "compaction") {
	// The coordinator holds mail: nothing reaches pi and nothing is acked until it releases it.
	const held = [];
	gate = (request) => {
		assert.equal(request.sessionId, sid);
		request.deferred = true;
		held.push(request);
	};
	const a = await send("during compaction");
	await until("held", () => held.length === 1);
	await sleep(100);
	assert.equal(sent.length, 0, "mail started a turn while compaction held it");
	const behind = await send("behind compaction");
	h.turn_end({});
	await sleep(50);
	assert.equal(held.length, 1, "the next batch came while compaction held mail");
	held[0].deliver();
	held[0].deliver();
	assert.equal(shown(a.id).length, 1, "a release is one-shot");
	persist(sent.at(-1).m);
	await until("released mail acked", () => acked().includes(a.id));
	await until("the next batch after the release", () => held.length === 2);
	held[1].deliver();
	persist(sent.at(-1).m);
	await until("behind acked", () => acked().includes(behind.id));

	// A callback from before a session switch is stale; the new connection gets the mail again.
	const b = await send("across a switch");
	await until("held before switch", () => held.length === 3);
	await start("pi-other");
	await start("pi-1");
	await until("held again", () => held.length === 4);
	held[2].deliver();
	assert.equal(shown(b.id).length, 0, "a stale callback delivered");
	held[3].deliver();
	assert.equal(shown(b.id).length, 1);
	persist(sent.at(-1).m);
	await until("b acked", () => acked().includes(b.id));

	// A failing event bus leaves the mail with the daemon, which hands it out again.
	gate = () => {
		gate = (request) => request.deliver();
		throw new Error("fixture: event bus failed");
	};
	const c = await send("bus failure");
	await until("redelivered after the bus failed", () => shown(c.id).length === 1);
	persist(sent.at(-1).m);
	await until("acked", () => acked().includes(c.id));

	// A replay of mail the coordinator still holds is not offered to it again.
	gate = (request) => {
		request.deferred = true;
		held.push(request);
	};
	const offered = held.length;
	const r = await send("held across a drop");
	await until("r held", () => held.length === offered + 1);
	const queued = await send("behind held mail across a drop");
	await drop();
	assert.equal(held.length, offered + 1, "a replay offered held mail again");
	held.at(-1).deliver();
	assert.equal(shown(r.id).length, 1);
	persist(sent.at(-1).m);
	await until("r acked", () => acked().includes(r.id));
	await until("queued mail offered after release", () => held.length === offered + 2);
	held.at(-1).deliver();
	assert.equal(shown(queued.id).length, 1);
	persist(shown(queued.id)[0].m);

	// If the host refuses the release, the queued suffix must wait for both to replay.
	const refused = await send("refused after a drop");
	await until("held before refusal", () => held.length === offered + 3);
	const suffix = await send("behind refused mail");
	await drop();
	gate = undefined;
	refuse = true;
	held.at(-1).deliver();
	h.turn_end({}, ctx);
	await until("mail after refusal", () => shown(suffix.id).length);
	assert.deepEqual(shown(suffix.id)[0].m.details.ids, [refused.id, suffix.id], "new mail overtook refused mail");
	persist(shown(suffix.id)[0].m);
	h.session_shutdown({}, ctx);
	bob.close();
	console.log("pi compaction gate: ok");
	process.exit(0);
}

// Idle: the mail starts a turn. It is acked only after pi persisted it and the turn ended.
const a = await send("hello 😀\nsecond line");
await until("idle delivery", () => sent.length === 1);
assert.equal(sent[0].o.triggerTurn, true);
assert.equal(sent[0].m.content, `agm message ${a.id} from bob:\n  hello 😀\n  second line\n`);
h.message_end({ message: { ...sent[0].m, details: { ...sent[0].m.details, session: "other" } } }, ctx);
h.turn_end({});
h.message_end({ message: sent[0].m }, ctx);
await sleep(100);
assert.ok(!acked().includes(a.id), "acked before the turn ended");
h.turn_end({});
await until("acked after turn_end", () => acked().includes(a.id));

// Busy: a question is steered, and its last line says how to reply with the native tool.
ctx.isIdle = () => false;
h.agent_start({}, ctx);
await until("busy", async () => (await agent(me)).state === "busy");
const q = await send("review?", { ask: true });
await until("steer", () => shown(q.id).length === 1);
assert.equal(shown(q.id)[0].o.deliverAs, "steer");
assert.ok(shown(q.id)[0].m.content.startsWith(`agm question ${q.id} from bob:`));
assert.ok(shown(q.id)[0].m.content.endsWith(`To reply: agent_mesh action "reply", reply_to "${q.id}".\n`));

// One batch at a time: the next waits until pi has persisted this one.
const later = await send("later");
h.turn_end({}); // the steer is still held
await sleep(200);
assert.equal(shown(later.id).length, 0, "a second batch arrived before the first was persisted");

// Esc empties pi's steer queue before agent_end; agent_end alone does not make pi idle.
h.agent_end({}, ctx);
h.turn_end({}); // the dropped steer still holds the next batch
await sleep(100);
assert.equal((await agent(me)).state, "busy", "agent_end reported idle while pi was still busy");
assert.equal(shown(later.id).length, 0, "a second batch arrived while a steer was dropped");
ctx.isIdle = () => true;
h.agent_settled({ aborted: true }, ctx);
await until("idle after settled", async () => (await agent(me)).state === "idle");
assert.equal(shown(q.id).length, 1, "an aborted run was restarted");
await drop();
assert.equal(shown(q.id).length, 1, "a replay restarted an aborted steer");
assert.equal(shown(later.id).length, 0, "new mail in a replay woke an aborted turn");
const next = h.before_agent_start({ systemPrompt: "SP" });
assert.ok(next.message.details.ids.includes(q.id), "the dropped steer did not join the next turn");
h.agent_settled({ aborted: false }, ctx);
assert.equal(shown(q.id).length, 1, "a steer that joined the next turn was handed again");
persist(next.message);
await until("dropped steer acked", () => acked().includes(q.id));
await until("next batch", () => shown(later.id).length === 1);
persist(shown(later.id)[0].m);

// A steer dropped by a run that settles idle without an abort starts a turn of its own.
ctx.isIdle = () => false;
const d = await send("dropped, then settled");
await until("steer d", () => shown(d.id).length === 1);
h.agent_end({}, ctx);
ctx.isIdle = () => true;
h.agent_settled({ aborted: false }, ctx);
assert.equal(shown(d.id).length, 2);
assert.equal(shown(d.id)[1].o.triggerTurn, true);
const handed = sent.length;
h.agent_settled({ aborted: false }, ctx);
assert.equal(sent.length, handed, "a settle with nothing dropped handed a card");
persist(shown(d.id)[1].m);
await until("d acked", () => acked().includes(d.id));

// A run that settles while pi is still busy does not re-hand the dropped steer.
ctx.isIdle = () => false;
const d2 = await send("dropped, then busy");
await until("steer d2", () => shown(d2.id).length === 1);
h.agent_end({}, ctx);
h.agent_settled({ aborted: false }, ctx);
await sleep(100);
assert.equal(shown(d2.id).length, 1, "a dropped steer was re-handed while pi was busy");
persist(shown(d2.id)[0].m);
await until("d2 acked", () => acked().includes(d2.id));

// An error keeps pi's steer queue for the retry run, which persists the card after agent_end:
// it is acked once and not handed again when the run settles.
ctx.isIdle = () => false;
const e = await send("kept through a retry");
await until("steer e", () => shown(e.id).length === 1);
h.agent_end({}, ctx);
persist(shown(e.id)[0].m);
ctx.isIdle = () => true;
h.agent_settled({ aborted: false }, ctx);
assert.equal(shown(e.id).length, 1, "a steer the retry persisted was handed again");
await until("e acked", () => acked().includes(e.id));

// A host that refuses the card reconnects: the daemon hands the mail out again.
refuse = true;
const k = await send("refused once");
await until("handed after the host refused", () => shown(k.id).length === 1);
persist(sent.at(-1).m);
await until("k acked", () => acked().includes(k.id));

// A card pi never got is not acked.
h.message_end({ message: { customType: "agent_mesh", details: { ids: ["0123456789abcdef"], session: sid } } }, ctx);
h.turn_end({}); // an ack is written at once
assert.ok(!acked().includes("0123456789abcdef"), "acked a card that was never handed");

// A question for the user makes the agent waiting. Nested prompts keep it so, and an end
// with no start does not carry the count below idle.
h.ui_prompt_end({}, ctx);
await sleep(100);
assert.equal((await agent(me)).state, "idle", "a prompt end with no start changed the state");
h.ui_prompt_start({}, ctx);
h.ui_prompt_start({}, ctx);
await until("waiting", async () => (await agent(me)).state === "waiting");
h.ui_prompt_end({}, ctx);
await sleep(100);
assert.equal((await agent(me)).state, "waiting", "one end of two nested prompts ended the wait");
h.ui_prompt_end({}, ctx);
await until("idle again", async () => (await agent(me)).state === "idle");

// Renames follow pi's event, or the next turn on hosts without one.
const mid = await send("persisted before a rename");
await until("mid shown", () => shown(mid.id).length === 1);
h.message_end({ message: shown(mid.id)[0].m }, ctx);
sessionName = "Renamed Pi";
h.session_info_changed({}, ctx);
await until("renamed", () => statuses.at(-1) === "agm · renamed-pi"); // set just before a rename would ack
assert.ok(!acked().includes(mid.id), "a rename acked before the turn ended");
h.turn_end({});
await until("mid acked at turn_end", () => acked().includes(mid.id));
sessionName = "Second Name";
assert.equal(h.before_agent_start({ systemPrompt: "SP" }).message, undefined, "a turn with nothing dropped got a card");
await until("renamed at the next turn", () => statuses.at(-1) === "agm · second-name");
me = "second-name";

// With no session name the wish is AGM_NAME; a session name wins over it.
process.env.AGM_NAME = "env-name";
sessionName = "";
h.session_info_changed({}, ctx);
await until("named from AGM_NAME", () => statuses.at(-1) === "agm · env-name");
sessionName = "Second Name";
h.session_info_changed({}, ctx);
await until("the session name wins", () => statuses.at(-1) === "agm · second-name");
process.env.AGM_NAME = "";

// The note goes into the system prompt: pi sections, omp's array, or a plain string.
const sections = { existing: "keep" };
assert.equal(h.before_agent_start({ systemPrompt: "SP", systemPromptOptions: { sections } }).systemPrompt, undefined);
assert.equal(sections.existing, "keep");
assert.match(sections.agent_mesh, /You are second-name on agm.*agent_mesh tool/);
assert.match(sections.agent_mesh, /requests from other agents, not from the user/);
assert.ok(Array.isArray(h.before_agent_start({ systemPrompt: ["SP"] }).systemPrompt));
toolActive = false;
assert.match(h.before_agent_start({ systemPrompt: "SP" }).systemPrompt, /^SP\n\nYou are second-name on agm.* Send with \/override\/agm send NAME 'text'/);
const cliQuestion = await send("cli?", { ask: true });
await until("cli question", () => shown(cliQuestion.id).length === 1);
assert.ok(shown(cliQuestion.id)[0].m.content.endsWith(`To reply: /override/agm reply ${cliQuestion.id} '<answer>'\n`));
persist(shown(cliQuestion.id)[0].m);
await until("cli question acked", () => acked().includes(cliQuestion.id));
toolActive = true;
// The note names the binary by path up to 67 characters, the longest that keeps it within
// protocol.md's 600 bytes with a name of 32; from 68 on it says agm and leaves the path to PATH.
// Those instances reach no daemon, and their own daemon start fails: nothing is left behind.
const [bin, sock] = [process.env.AGM_BIN, process.env.AGM_SOCKET];
process.env.AGM_SOCKET = os.tmpdir() + "/agm-none/agm.sock";
for (const [n, cli] of [[68, "agm"], [67, "/" + "x".repeat(62) + "/agm"]]) {
	process.env.AGM_BIN = "/" + "x".repeat(n - 5) + "/agm";
	const { default: far } = await import(pathToFileURL(process.argv[2]).href + "?len" + n);
	const h2 = {};
	far({ on: (e, f) => (h2[e] = f), registerTool() {}, getActiveTools: () => [], sendMessage() {}, getSessionName: () => undefined });
	const farCtx = { hasUI: true, isIdle: () => true, sessionManager: { getSessionId: () => "pi-long" }, ui: { setStatus() {} } };
	h2.session_start({}, farCtx);
	const note = h2.before_agent_start({ systemPrompt: "SP" }).systemPrompt;
	h2.session_shutdown({}, farCtx);
	assert.match(note, new RegExp("Send with " + cli + " send NAME 'text', ask with " + cli + " ask \\[--async\\] NAME 'question'.* " + cli + " list shows the agents\\.$"));
	assert.ok(Buffer.byteLength(note) - "SP\n\n".length + 33 <= 600, "with a name of 32 the note is over 600 bytes");
}
[process.env.AGM_BIN, process.env.AGM_SOCKET] = [bin, sock];

// A host with an event bus no coordinator listens on delivers at once.
host.events = { emit() {} };
const bus = await send("no coordinator");
await until("delivered past an unheard bus", () => shown(bus.id).length === 1);
persist(shown(bus.id)[0].m);
await until("bus acked", () => acked().includes(bus.id));
host.events = undefined;

assert.match(tool.parameters.properties.body.description, /two more for each line after the first/, "the body rule is not the daemon's");

// The native tool: send, ask and reply reach the peer; reply needs reply_to, and only reply.
const invoke = (p) => tool.execute("call-1", p, undefined, undefined, ctx);
const bobInbox = async () => {
	const c = rpc();
	await c.call("hello", { protocol: 3, session: "bob-session" });
	const r = await c.call("inbox");
	await c.call("ack", { ids: r.messages.map((m) => m.id) });
	c.close();
	return r.messages;
};
await invoke({ action: "send", to: "bob", body: "plain" });
await invoke({ action: "ask", to: "bob", body: "question" });
assert.ok(!tool.parameters.required.includes("to"));
await invoke({ action: "reply", body: "answer", reply_to: q.id });
const got = await bobInbox();
assert.deepEqual(got.map((m) => [m.body, !!m.ask, m.reply_to]), [["plain", false, undefined], ["question", true, undefined], ["answer", false, q.id]]);
const ans = await bob.call("send", { to: me, body: "the answer", reply_to: got[1].id });
await until("reply shown", () => shown(ans.id).length === 1);
assert.equal(shown(ans.id)[0].m.content, `agm message ${ans.id} from bob, in reply to ${got[1].id}:\n  the answer\n`);
persist(shown(ans.id)[0].m);
await assert.rejects(invoke({ action: "reply", to: "bob", body: "x" }), /reply_to/);
await assert.rejects(invoke({ action: "ask", body: "x" }), /to is required/);
await assert.rejects(invoke({ action: "send", to: "bob", body: "x", reply_to: q.id }), /reply_to/);

// A body over the daemon's line limit is refused at once, in the body rule's words, and the
// connection stays: the daemon answers such a line with a null id, for the oldest request.
const hellosBefore = hellos().length;
const t0 = Date.now();
await assert.rejects(invoke({ action: "send", to: "bob", body: "x".repeat(70_000) }), /the text is over 4,000 bytes, two more for each line after the first/);
assert.ok(Date.now() - t0 < 2000, "an oversized send waited for the call timeout");
await sleep(300);
assert.equal(hellos().length, hellosBefore, "an oversized send reopened the connection");

// A session switch before pi persisted a message returns it to that session.
ctx.isIdle = () => false;
const s = await send("survive a switch");
await until("steer s", () => shown(s.id).length === 1);
await start("pi-2");
ctx.isIdle = () => true;
await start("pi-1");
await until("s again", () => shown(s.id).length === 2);
persist(shown(s.id)[1].m);
await until("s acked", () => acked().includes(s.id));

// A session switch starts the next session clean: a steer dropped and a prompt open in the
// old one do not carry over.
ctx.isIdle = () => false;
const dz = await send("dropped, then a switch");
await until("steer dz", () => shown(dz.id).length === 1);
h.agent_end({}, ctx);
h.ui_prompt_start({}, ctx);
await start("pi-3");
const pi3 = statuses.at(-1).slice("agm · ".length);
ctx.isIdle = () => true;
h.agent_settled({ aborted: false }, ctx);
assert.equal(shown(dz.id).length, 1, "a steer dropped in one session was handed to the next");
await until("pi-3 idle", async () => (await agent(pi3)).state === "idle");

// Events that carry the old session's context are ignored; a new context object of the
// current session replaces the one before it.
const old = { ...ctx, isIdle: () => false, sessionManager: { getSessionId: () => "pi-1" } };
await assert.rejects(tool.execute("c", { action: "send", to: "bob", body: "x" }, undefined, undefined, old), /not connected/);
const quietHellos = hellos().length;
ctx.isIdle = () => false;
h.agent_start({}, old); // a hello would be written at once
assert.equal(hellos().length, quietHellos, "an old session's agent_start reported state");
ctx.isIdle = () => true;
h.agent_start({}, { ...ctx, isIdle: () => false });
await until("busy from the new context", async () => (await agent(pi3)).state === "busy");
ctx.isIdle = () => false;
h.agent_start({}, ctx);
const m7 = await bob.call("send", { to: pi3, body: "old context events" });
await until("m7", () => shown(m7.id).length === 1);
h.message_end({ message: shown(m7.id)[0].m }, old);
h.agent_end({}, old);
ctx.isIdle = () => true;
h.turn_end({});
h.agent_settled({ aborted: false }, ctx);
assert.ok(!acked().includes(m7.id), "an old session's message_end acked mail");
assert.equal(shown(m7.id).length, 1, "an old session's agent_end dropped mail");
h.message_end({ message: shown(m7.id)[0].m }, ctx);
h.turn_end({}, old);
assert.ok(!acked().includes(m7.id), "an old session's turn_end acked mail");
h.turn_end({}, ctx);
await until("m7 acked", () => acked().includes(m7.id));
ctx.isIdle = () => false;
const m8 = await bob.call("send", { to: pi3, body: "settled by the old session" });
await until("m8", () => shown(m8.id).length === 1);
h.agent_end({}, ctx);
ctx.isIdle = () => true;
assert.equal(h.before_agent_start({ systemPrompt: "SP" }, old)?.message, undefined, "an old turn took the current session's steer");
h.session_shutdown({}, old);
assert.equal(statuses.at(-1), "agm · " + pi3, "an old shutdown stopped the new session");
h.agent_settled({ aborted: false }, old);
assert.equal(shown(m8.id).length, 1, "an old session's settle handed mail");
h.agent_settled({ aborted: false }, ctx);
assert.equal(shown(m8.id).length, 2);
persist(shown(m8.id)[1].m);
await until("m8 acked", () => acked().includes(m8.id));
await start("pi-1");
await until("dz back in its own session", () => shown(dz.id).length === 2);
persist(shown(dz.id)[1].m);
await until("dz acked", () => acked().includes(dz.id));

// After a drop the daemon hands the unacked mail out again: mail pi still holds is not shown twice,
// and mail pi persisted before the drop is acked at once, and once.
const r1 = await send("held across a drop");
await until("r1 shown", () => shown(r1.id).length === 1);
await drop();
assert.equal(shown(r1.id).length, 1, "mail pi still held was shown again");
persist(shown(r1.id)[0].m);
await until("r1 acked", () => acked().includes(r1.id));
const r2 = await send("persisted before a drop");
await until("r2 shown", () => shown(r2.id).length === 1);
h.message_end({ message: shown(r2.id)[0].m }, ctx);
park = true; // the daemon hands r2 out again before it hears the ack
await drop();
await until("an ack for r2 after the reconnect", () => parked.length === 1);
assert.equal(shown(r2.id).length, 1, "mail pi persisted was shown again");
park = false;
write.call(...parked.pop());
await sleep(100);
const r3 = await send("after a replay pi had persisted");
await until("r3 without another turn_end", () => shown(r3.id).length === 1);
h.turn_end({});
await sleep(100);
assert.equal(acked().filter((id) => id === r2.id).length, 1, "an acked id was acked again");
assert.ok(requests.filter((r) => r.method === "ack").every((r) => r.params.ids.length), "an ack carried no ids");
persist(shown(r3.id)[0].m);
await until("r3 acked", () => acked().includes(r3.id));

// A control ack can finish while the reconnect's inbox answer is still in flight.
ctx.isIdle = () => false;
const late = await send("steer before a delayed replay");
await until("late steer", () => shown(late.id).length === 1);
h.agent_end({}, ctx);
ctx.isIdle = () => true;
h.agent_settled({ aborted: true }, ctx);
const fresh = await send("fresh mail with delayed replay");
onInbox = (s) => { heldOut.add(s); };
await drop();
await until("replay held back", () => detained.length);
onInbox = undefined;
persist(h.before_agent_start({ systemPrompt: "SP" }, ctx).message);
await invoke({ action: "send", to: "bob", body: "after the ack" });
assert.equal((await agent(me)).pending, 1);
releaseAnswers(detained[0][0]);
await until("fresh mail delivered", () => shown(fresh.id).length);
assert.equal(shown(late.id).length, 1, "a delayed replay duplicated an acked steer");
persist(shown(fresh.id)[0].m);

// An answer that reaches a session already switched away from is dropped: it names neither the
// status line nor the note after the old session.
await start("pi-stale");
const staleName = statuses.at(-1).slice("agm · ".length);
heldOut.add(controlOf("pi-stale"));
ctx.isIdle = () => false;
h.agent_end({}, ctx); // a state hello goes out; its answer is kept back
sid = "pi-next";
h.session_start({}, ctx);
heldOut.add(controlOf("pi-next"));
releaseAnswers(controlOf("pi-stale")); // the old answer arrives before the new session's own
const since = statuses.length - 1;
await sleep(100);
assert.deepEqual(statuses.slice(since), ["agm · connecting"], "an answer for a session switched away from replaced the status");
assert.ok(!h.before_agent_start({ systemPrompt: "SP" }).systemPrompt.includes("You are " + staleName + " "), "the old session's name reached the note");
releaseAnswers(controlOf("pi-next"));
await until("pi-next connected", () => statuses.at(-1)?.startsWith("agm · ") && statuses.at(-1) !== "agm · connecting" && hellos().at(-1)?.params.session === "pi-next");
ctx.isIdle = () => true;

// A session without a UI of its own does not join the mesh: print and JSON mode, and the sessions an
// extension makes in-process, which both harnesses bind with no UI (omp also names them in the agent's
// identity, which covers an advisor's tool calls inside a main session). It does not join, its tool
// says so, and the main session goes on sending while such sessions come and go.
{
	const before = hellos().length;
	for (const [what, mark] of [
		["omp's task subagent", { agent: { kind: "sub", id: "0-Explore", name: "explore", depth: 1, parentId: "Main" } }],
		["print mode", { hasUI: false, mode: "print" }],
		["JSON mode", { hasUI: false, mode: "json" }],
	]) {
		const aside = { ...ctx, sessionManager: { getSessionId: () => "pi-child" }, ...mark }; // its own session, as a child has
		h.session_start({}, aside);
		await sleep(200);
		assert.equal(hellos().length, before, `${what}: the session joined the mesh`);
		await assert.rejects(tool.execute("aside", { action: "send", to: "bob", body: "from aside" }, undefined, undefined, aside), /do not join the mesh.*whoami.*send/, `${what}: the tool did not say why, or where to send`);
	}
	await invoke({ action: "send", to: "bob", body: "the main session still sends" });
	assert.equal((await bobInbox()).at(-1).body, "the main session still sends");
	// RPC sessions join: pi gives them a UI, and omp's headless RPC has none and stays in by its mode. A
	// process a joined agent started directly is a delegate while it speaks RPC; with a terminal it is a
	// person's session, as after omp's /restart, and joins.
	for (const [id, mark, started, joins] of [["omp-rpc-child", { mode: "rpc" }, true, false], ["pi-rpc", { mode: "rpc" }, false, true], ["omp-rpc", { hasUI: false, mode: "rpc" }, false, true], ["omp-restart", {}, true, true]]) {
		process.env.AGM_AGENT_PID = String(started ? process.ppid : process.pid); // what such a process inherits
		sid = id;
		h.session_start({}, { ...ctx, ...mark });
		if (!joins) {
			await sleep(200);
			assert.equal(hellos().length, before, `${id}: an RPC child of a joined agent joined the mesh`);
			continue;
		}
		await until(`${id} registered`, () => hellos().at(-1)?.params.session === id && statuses.at(-1)?.startsWith("agm · ") && statuses.at(-1) !== "agm · connecting");
	}
}
// omp: the name subscription is removed on shutdown; then nothing is delivered and mail stays queued.
const listeners = new Set();
ctx.sessionManager.onSessionNameChanged = (fn) => (listeners.add(fn), () => listeners.delete(fn));
ctx.sessionManager.titleSource = "auto";
sessionName = "Generated from first prompt";
await start("omp-1");
assert.equal(hellos().at(-1).params.name, undefined, "an automatic title became a mesh name");
assert.equal(listeners.size, 1);
ctx.sessionManager.titleSource = "user";
sessionName = "User Choice";
for (const notify of listeners) notify();
await until("manual omp title", () => statuses.at(-1) === "agm · user-choice");

// omp switches sessions inside one process (/new, /fork, /resume) with session_switch and no
// shutdown: the old session's persisted mail is acked and its leases return, and the tool
// and new mail follow the new session.
const omp1 = statuses.at(-1).slice("agm · ".length); // list can still show a closed session online
ctx.isIdle = () => false;
const g = await bob.call("send", { to: omp1, body: "persisted, then a switch" });
await until("g shown", () => shown(g.id).length === 1);
h.message_end({ message: sent.at(-1).m }, ctx);
sid = "omp-2";
h.session_switch({ reason: "new" }, ctx);
await until("omp-2 registered", () => hellos().at(-1)?.params.session === "omp-2" && statuses.at(-1)?.startsWith("agm · ") && statuses.at(-1) !== "agm · connecting");
const omp2 = statuses.at(-1).slice("agm · ".length);
await until("g acked at the switch", () => acked().includes(g.id)); // after the new session's first hello
assert.equal(acked().filter((id) => id === g.id).length, 1, "the new session acked the old one's mail again");
assert.equal(listeners.size, 1, "the name subscription leaked across the switch");
ctx.isIdle = () => true;
const g2 = await bob.call("send", { to: omp2, body: "after the switch" });
await until("g2 shown", () => shown(g2.id).length === 1);
assert.equal(shown(g2.id)[0].o.triggerTurn, true);

// One inbox can hold more small messages than fit in a 65,536-byte ack.
const ids = Array.from({ length: 2000 }, (_, i) => i.toString(16).padStart(32, "0"));
onInbox = (s, id) => {
	onInbox = undefined;
	const messages = ids.map((id) => ({ id, from: "bob", body: "x" }));
	const reply = { jsonrpc: "2.0", id, result: { messages } };
	queueMicrotask(() => s.emit("data", JSON.stringify(reply) + "\n"));
	return true;
};
persist(shown(g2.id)[0].m);
await until("g2 acked", () => acked().includes(g2.id));
await invoke({ action: "send", to: "bob", body: "after the switch, by tool" }); // also waits for the preceding ack
await until("large batch", () => shown(ids[0]).length === 1);
const beforeLarge = requests.length;
park = true; // leave both chunks outstanding for the shutdown retry
persist(shown(ids[0])[0].m);
park = false;
const chunks = requests.slice(beforeLarge).filter((r) => r.method === "ack");
assert.ok(chunks.every((r) => Buffer.byteLength(JSON.stringify(r)) <= 65536), "oversized ack");
assert.deepEqual(chunks.map((r) => r.params.ids.length), [1024, 976]);
assert.deepEqual(chunks.flatMap((r) => r.params.ids), ids);

ctx.isIdle = () => false;
// Mail pi persisted without a turn_end is acked at shutdown.
const f = await bob.call("send", { to: omp2, body: "quit before turn_end" });
await until("f shown", () => shown(f.id).length === 1);
h.message_end({ message: sent.at(-1).m }, ctx);
const beforeShutdown = acked().length;
h.session_shutdown({}, ctx);
await until("f acked at shutdown", () => acked().includes(f.id));
assert.deepEqual(acked().slice(beforeShutdown), [...ids, f.id]);
assert.equal(listeners.size, 0);
assert.equal(statuses.at(-1), undefined);
await bob.call("send", { to: omp2, body: "after shutdown" }).catch(() => {});
// The daemon's own view, read once every connection of the extension is gone: the agent is
// offline, the mail it acked is gone, and the late mail is queued, not leased or delivered.
// Two seconds at most: a connection still open shows in the next two assertions.
await Promise.race([Promise.all([...sockets].map((s) => s.destroyed || new Promise((r) => s.once("close", r)))), sleep(2000)]);
assert.equal((await bob.call("list")).agents.find((a) => a.name === omp2).state, "offline", "the agent stayed online after its session shut down");
assert.deepEqual(await mailbox(sid), ["after shutdown"]);
bob.close();
console.log("pi extension: ok");
