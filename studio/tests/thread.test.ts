import test from "node:test";
import assert from "node:assert/strict";
import { thread, kind, type Traffic } from "../src/model.ts";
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
