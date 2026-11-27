import test from "node:test";
import assert from "node:assert/strict";
import { layoutForest, bundleTraffic } from "../src/layout.ts";

test("forest keeps independent roots and true edges", () => {
	const f = layoutForest([
		{ id: "b", parent: "a" },
		{ id: "a" },
		{ id: "z" },
		{ id: "o", parent: "gone" },
	]);
	assert.deepEqual(f.edges, [{ from: "a", to: "b" }]);
	assert.equal(f.pos.size, 4);
	assert.equal(f.pos.get("a")!.x, 0);
	assert.equal(f.pos.get("b")!.x, 300);
	assert.equal(f.pos.get("o")!.x, 0);
});

test("layout ignores input order", () => {
	const s = [{ id: "a" }, { id: "b", parent: "a" }, { id: "c" }];
	assert.deepEqual(
		[...layoutForest(s).pos],
		[...layoutForest([...s].reverse()).pos],
	);
});

test("cycles and self parents terminate", () => {
	const f = layoutForest([
		{ id: "a", parent: "b" },
		{ id: "b", parent: "a" },
		{ id: "s", parent: "s" },
	]);
	assert.equal(f.pos.size, 3);
	assert.equal(f.edges.length, 2);
});

test("bundles per directed pair, latest wins, unknown hidden", () => {
	const k = new Set(["a", "b"]);
	const r = bundleTraffic(
		[
			{ id: "1", from: "a", to: "b", at: 1, expects_reply: true },
			{ id: "2", from: "a", to: "b", at: 2, reply_to: "0" },
			{ id: "3", from: "a", to: "x", at: 3 },
		],
		k,
	);
	assert.equal(r.bundles.length, 1);
	assert.equal(r.bundles[0]!.count, 2);
	assert.equal(r.bundles[0]!.latestId, "2");
	assert.equal(r.bundles[0]!.kind, "reply");
	assert.equal(r.hidden, 1);
});
