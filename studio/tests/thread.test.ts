import test from "node:test";
import assert from "node:assert/strict";
import {
	delivery,
	kind,
	stateOf,
	thread,
	unanswered,
	type Session,
	type Traffic,
} from "../src/model.ts";
const row = (id: string, reply_to?: string): Traffic => ({
	id,
	reply_to,
	from: "a",
	to: "b",
	at: "t",
});
test("includes branched retained replies to an evicted parent but not unrelated participants", () => {
	const rows = [
		row("b", "gone"),
		row("c", "gone"),
		row("d", "c"),
		row("same-peers"),
	];
	assert.deepEqual(thread(rows, "b"), new Set(["b", "gone", "c", "d"]));
});
test("cyclic data terminates and replies remain replies", () => {
	assert.deepEqual(
		thread([row("a", "b"), row("b", "a")], "b"),
		new Set(["a", "b"]),
	);
	assert.equal(kind({ ...row("r", "a"), expects_reply: true }), "reply");
});
test("delivery reports only what the broker confirmed", () => {
	const ask = { ...row("q"), expects_reply: true };
	assert.equal(delivery([ask], ask), "awaiting reply");
	assert.equal(delivery([ask, row("r", "q")], ask), "replied");
	const send = row("s");
	assert.equal(delivery([send], send), "unseen");
	const seen = { ...send, seen_at: "t" };
	assert.equal(delivery([seen], seen), "seen");
});
test("a session shows the harness state while it is reachable, else offline", () => {
	const s: Session = { id: "a", live: true, activity: "busy", queued: 0 };
	assert.equal(stateOf(s), "busy");
	assert.equal(stateOf({ ...s, live: false, activity: "busy" }), "offline");
	assert.equal(stateOf({ ...s, live: false, activity: undefined, connected: true }), "unknown");
});
test("unanswered lists asks no retained row answers", () => {
	const ask = (id: string) => ({ ...row(id), expects_reply: true });
	const rows = [ask("q1"), ask("q2"), row("r", "q1"), { ...row("x", "q9"), expects_reply: true }, row("s")];
	assert.deepEqual(unanswered(rows).map((r) => r.id), ["q2"]);
});
