import { test, expect } from "@playwright/test";
import { spawn, execFileSync, type ChildProcess } from "node:child_process";
import { createConnection, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { mkdtempSync, rmSync, existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { once } from "node:events";
import { createInterface } from "node:readline";

test("trace a retained thread and exit only Studio", async ({ page }, info) => {
	const bin = resolve(process.env.STUDIO_TEST_AGM ?? "../agm");
	const home = mkdtempSync(join(tmpdir(), "agm-ui-")),
		sock = join(home, "m.sock");
	const env = { HOME: home, AGM_SOCKET: sock, PATH: process.env.PATH };
	const children: ChildProcess[] = [],
		conns: Socket[] = [];
	function start(args: string[]) {
		const p = spawn(bin, args, {
			env,
			cwd: home,
			stdio: ["ignore", "pipe", "pipe"],
		});
		children.push(p);
		return p;
	}
	async function peer(id: string, name: string, harness: string) {
		const nc = createConnection(sock);
		conns.push(nc);
		await once(nc, "connect");
		const lines = createInterface({ input: nc })[Symbol.asyncIterator]();
		let seq = 0;
		async function rpc(op: string, fields: object = {}) {
			nc.write(JSON.stringify({ id: ++seq, op, ...fields }) + "\n");
			for (;;) {
				const next = await lines.next();
				if (next.done) throw Error("closed");
				const r = JSON.parse(next.value);
				if (r.id !== seq) continue;
				if (r.error) throw Error(r.error.message);
				return r.result;
			}
		}
		await rpc("hello", { session: { id, name, harness }, subscribe: true });
		return rpc;
	}
	try {
		const daemon = start(["daemon"]);
		await expect.poll(() => existsSync(sock)).toBeTruthy();
		const lead = await peer("lead", "Release lead", "pi");
		await lead("spawn", { session: { name: "Compiler" } });
		const dev = await peer("dev", "Compiler", "codex");
		await lead("spawn", { session: { name: "Reviewer" } });
		const review = await peer("review", "Reviewer", "omp");
		for (const [i, n, h] of [
			["qa", "Test lab", "pi"],
			["docs", "Docs", "muse"],
			["bridge", "Bridge", "shell"],
			["ui", "Studio UI", "droid"],
			["ops", "Packaging", "shell"],
		])
			await peer(i, n, h);
		await lead("send", { to: "dev", text: "not for the observer" });
		const ask = await dev("send", {
			to: "review",
			text: "private body",
			expects_reply: true,
			no_wait: true,
		});
		await review("send", { reply_to: ask.id, text: "private reply" });
		const studio = start(["studio", "-no-open"]);
		const stdout = createInterface({ input: studio.stdout! });
		const [url] = await once(stdout, "line");
		stdout.close();
		const faults: string[] = [];
		page.on("pageerror", (e) => faults.push(e.message));
		await page.goto(String(url));
		await expect(
			page
				.getByRole("button", {
					name: "ask from Compiler to Reviewer",
					exact: false,
				})
				.last(),
		).toBeVisible();
		await expect(page.locator(".station-btn")).toHaveCount(8);
		await expect(page.locator(".event")).toHaveCount(3);
		await page
			.locator(".event")
			.filter({ has: page.locator(".tag.ask") })
			.click();
		await expect(page.locator(".event")).toHaveCount(2);
		await expect(page.locator(".inspector")).toContainText(
			"2 retained messages",
		);
		await page.getByRole("button", { name: "Clear focus" }).click();
		await page.locator(".roster-row").filter({ hasText: "Compiler" }).click();
		await expect(page.locator(".inspector")).toContainText("Release lead");
		await page.getByRole("button", { name: "Freeze view" }).click();
		await expect(
			page.getByRole("button", { name: "Resume view" }),
		).toBeVisible();
		await page.getByRole("button", { name: "Clear focus" }).click();
		await page.screenshot({ path: info.outputPath("atlas-desktop.png") });
		await page.setViewportSize({ width: 390, height: 844 });
		await expect
			.poll(() =>
				page.evaluate(
					() => document.documentElement.scrollWidth <= window.innerWidth,
				),
			)
			.toBe(true);
		await page.screenshot({ path: info.outputPath("atlas-mobile.png") });
		expect(await page.locator("body").innerText()).not.toContain(
			"private body",
		);
		const exited = once(studio, "exit");
		await page.getByRole("button", { name: "Close Studio" }).click();
		await expect(
			page.getByRole("heading", { name: "Studio closed." }),
		).toBeVisible();
		await exited;
		expect(daemon.exitCode).toBeNull();
		expect(
			execFileSync(bin, ["list", "-json"], { env, encoding: "utf8" }),
		).toContain("Compiler");
		expect(faults).toEqual([]);
	} finally {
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
	}
});

test("an offline mesh stays asleep and closing the last tab exits Studio", async ({
	page,
}) => {
	const home = mkdtempSync(join(tmpdir(), "agm-ui-")),
		sock = join(home, "m.sock");
	const bin = resolve(process.env.STUDIO_TEST_AGM ?? "../agm");
	const studio = spawn(bin, ["studio", "-no-open"], {
		cwd: home,
		env: { HOME: home, AGM_SOCKET: sock, PATH: process.env.PATH },
		stdio: ["ignore", "pipe", "pipe"],
	});
	const exited = once(studio, "exit");
	try {
		const lines = createInterface({ input: studio.stdout! });
		const [url] = await once(lines, "line");
		lines.close();
		await page.goto(String(url));
		await expect(
			page.getByText("Mesh offline.", { exact: false }),
		).toBeVisible();
		// Reload reconnects within the grace period, even after the fragment was scrubbed.
		await page.reload();
		await expect(
			page.getByText("Mesh offline.", { exact: false }),
		).toBeVisible();
		await page.close();
		await expect.poll(() => studio.exitCode, { timeout: 12000 }).toBe(0);
		expect(existsSync(sock)).toBe(false);
	} finally {
		if (studio.exitCode === null && studio.signalCode === null) studio.kill();
		await exited;
		rmSync(home, { force: true, recursive: true });
	}
});
