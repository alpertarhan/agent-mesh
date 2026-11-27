import test from "node:test";
import assert from "node:assert/strict";
import {
	arrange,
	cables,
	NODE_H,
	NODE_W,
	pairKey,
	port,
} from "../src/layout.ts";

const traffic = [
	{ id: "1", from: "a", to: "b", at: 1, expects_reply: true },
	{ id: "2", from: "b", to: "a", at: 2, reply_to: "1" },
	{ id: "3", from: "a", to: "x", at: 3 },
	{ id: "4", from: "a", to: "a", at: 4 },
];

test("one cable per pair, both directions counted, unknown agents left out", () => {
	const r = cables(traffic, new Set(["a", "b"]));
	assert.equal(r.length, 1);
	assert.equal(r[0]!.key, pairKey("b", "a"));
	assert.deepEqual(
		[r[0]!.a, r[0]!.asks, r[0]!.replies, r[0]!.sends],
		["a", 1, 1, 0],
	);
	assert.equal(r[0]!.recent[0]!.id, "2"); // newest first
	assert.deepEqual(
		r.map((c) => [c.key, c.asks, c.replies, c.sends]),
		cables([...traffic].reverse(), new Set(["b", "a"])).map((c) => [
			c.key,
			c.asks,
			c.replies,
			c.sends,
		]),
	);
});

test("the most connected agent sits in the centre, idle agents below", () => {
	const links = cables(
		[
			{ id: "1", from: "hub", to: "x", at: 1 },
			{ id: "2", from: "hub", to: "y", at: 2 },
			{ id: "3", from: "hub", to: "z", at: 3 },
			{ id: "4", from: "x", to: "y", at: 4 },
		],
		new Set(["hub", "x", "y", "z"]),
	);
	const sessions = [{ id: "idle" }, { id: "z" }, { id: "hub" }, { id: "y" }, { id: "x" }];
	const p = arrange(sessions, links);
	assert.equal(p.size, 5);
	assert.deepEqual(p.get("hub"), { x: -NODE_W / 2, y: -NODE_H / 2 });
	for (const id of ["x", "y", "z"])
		assert.ok(
			Math.hypot(p.get(id)!.x + NODE_W / 2, p.get(id)!.y + NODE_H / 2) > 150,
			id,
		);
	assert.ok(p.get("idle")!.y > p.get("x")!.y);
	assert.deepEqual(p, arrange([...sessions].reverse(), links));
});

test("a port sits in the middle of a side, outside the housing", () => {
	const node = { x: 10, y: 20 };
	assert.deepEqual(port(node, "right"), { x: 10 + NODE_W + 9, y: 20 + NODE_H / 2 });
	assert.deepEqual(port(node, "left"), { x: 10 - 9, y: 20 + NODE_H / 2 });
	assert.deepEqual(port(node, "top"), { x: 10 + NODE_W / 2, y: 20 - 9 });
	assert.deepEqual(port(node, "bottom"), { x: 10 + NODE_W / 2, y: 20 + NODE_H + 9 });
});
