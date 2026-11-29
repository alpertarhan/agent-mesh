import { test, expect } from "@playwright/test";
import { spawn, execFileSync, type ChildProcess } from "node:child_process";
import { createConnection, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { mkdtempSync, rmSync, existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { once } from "node:events";
import { createInterface } from "node:readline";

test("watch a live mesh, read a thread in full and exit only Studio", async ({ page }, info) => {
	const bin = resolve(process.env.STUDIO_TEST_AGM ?? "../agm");
	const home = mkdtempSync(join(tmpdir(), "agm-ui-")),
		sock = join(home, "m.sock");
	const env = { HOME: home, AGM_SOCKET: sock, PATH: process.env.PATH };
	const children: ChildProcess[] = [];
	const conns: Socket[] = [];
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
		const rest: Record<string, Awaited<ReturnType<typeof peer>>> = {};
		for (const [i, n, h] of [
			["qa", "Test lab", "pi"],
			["docs", "Docs", "muse"],
			["bridge", "Bridge", "shell"],
			["ui", "Studio UI", "droid"],
			["ops", "Packaging", "shell"],
		])
			rest[i] = await peer(i, n, h);
		// Self-declared lead, no spawn: the mark and the count treat it like a spawned child.
		await rest.qa("report_to", { lead: "lead" });
		await dev("observe", { presence: { state: "busy", active_tools: ["bash", "read", "edit"] } });
		await dev("task", { task: { summary: "fix the build" } });
		await rest.ui("observe", { presence: { state: "busy", active_tools: ["edit", "grep"] } });
		await lead("send", { to: "dev", text: "not for the observer" });
		// Longer than a preview: the tail may only appear once the message is selected.
		const ask = await dev("send", {
			to: "review",
			text: "private body ".repeat(20) + "TAIL-MARKER",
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
		await expect(page.locator(".agent")).toHaveCount(8);
		await expect(page.locator(".row")).toHaveCount(3);
		await expect(page.locator(".cable")).toHaveCount(2);
		// Spawned agents say whom they are under; the lead counts its reports.
		const lead$ = page.locator(".agent").filter({ has: page.getByRole("heading", { name: "Release lead", exact: true }) });
		await expect(lead$.locator(".reports > span[aria-hidden]")).toHaveText("3");
		await expect(lead$.locator(".reports")).toHaveAttribute("title", "3 agents report to Release lead");
		await expect(page.locator(".agent .under")).toHaveText(Array(3).fill("under Release lead"));
		// Under a task the first tool in use shares the hero line after the age; without one it has
		// the second line to itself, so a queued count cannot cut its name. The title lists all of them.
		const compiler$ = page.locator(".agent").filter({ has: page.getByRole("heading", { name: "Compiler", exact: true }) });
		await expect(compiler$.locator(".hero time + .tool")).toHaveText("· bash +2");
		await expect(compiler$.locator(".hero .tool")).toHaveAttribute("title", "Tools in use: bash, read, edit");
		await expect(compiler$.locator(".screen p.task")).toHaveText("fix the build");
		const ui$ = page.locator(".agent").filter({ has: page.getByRole("heading", { name: "Studio UI", exact: true }) });
		await expect(ui$.locator(".screen p.tools")).toHaveText("edit +1");
		await expect(ui$.locator(".screen p.tools")).toHaveAttribute("title", "Tools in use: edit, grep");
		await expect(ui$.locator(".hero .tool")).toHaveCount(0);
		await expect(page.locator(".tag")).toHaveCount(2);
		expect(await page.locator("body").innerText()).not.toContain(
			"TAIL-MARKER",
		);
		await page.locator(".row.ask").click();
		const inspector = page.locator(".inspector");
		await expect(inspector).toContainText("TAIL-MARKER");
		await expect(inspector).toContainText(
			"2 retained messages in this thread",
		);
		// The tray floats over the board: opening it does not move the viewport.
		const viewport = () => page.locator(".react-flow__viewport").evaluate((el) => (el as HTMLElement).style.transform);
		const before = await viewport();
		await page.locator(".row.ask").click();
		await expect(inspector).toBeVisible();
		expect(await viewport()).toBe(before);
		// Show conversation narrows the feed to the pair, both ways, and the chip brings the rest back.
		await inspector.getByRole("button", { name: "Show conversation" }).click();
		await expect(page.locator(".row")).toHaveCount(2);
		await page.getByRole("button", { name: /Show every message/ }).click();
		await expect(page.locator(".row")).toHaveCount(3);
		await page.getByRole("button", { name: "Close details" }).click();
		// Enter on a focused housing opens its tray; Escape closes it. While the lead is selected,
		// its family stays bright and its pairs without a cable get a trace.
		await page
			.locator(".react-flow__node-agent")
			.filter({ has: page.getByRole("heading", { name: "Release lead", exact: true }) })
			.focus();
		await page.keyboard.press("Enter");
		await expect(inspector).toBeVisible();
		await expect(page.locator("path.trace")).toHaveCount(2);
		await expect(page.locator(".agent[data-dim]")).toHaveCount(4);
		await page.keyboard.press("Escape");
		await expect(inspector).toBeHidden();
		await expect(page.locator("path.trace")).toHaveCount(0);
		// A message accepted while the page is open reaches the feed without a reload.
		await lead("send", { to: "docs", text: "live one" });
		await expect(page.locator(".row")).toHaveCount(4);
		await expect(page.locator(".row").first()).toContainText("live one");
		// Freeze holds the view; Resume applies what arrived meanwhile.
		await page.getByRole("button", { name: "Freeze", exact: true }).click();
		await lead("send", { to: "ops", text: "held one" });
		await expect(page.locator(".status")).toContainText("Frozen · 1 new since");
		await expect(page.locator(".row")).toHaveCount(4);
		await page.getByRole("button", { name: "Freeze", exact: true }).click();
		await expect(page.locator(".row")).toHaveCount(5);
		await page.locator(".agent").filter({ has: page.getByRole("heading", { name: "Compiler", exact: true }) }).click();
		await expect(
			inspector.getByRole("heading", { name: "Compiler", exact: true }),
		).toBeVisible();
		await expect(inspector).toContainText("codex");
		await page.getByRole("button", { name: "Close details" }).click();
		await page.screenshot({ path: info.outputPath("live-desktop.png") });
		await page.setViewportSize({ width: 390, height: 844 });
		await expect
			.poll(() =>
				page.evaluate(
					() => document.documentElement.scrollWidth <= window.innerWidth,
				),
			)
			.toBe(true);
		// The board refits itself when its window changes shape.
		await page.waitForTimeout(600);
		await page.screenshot({ path: info.outputPath("live-mobile.png") });
		const exited = once(studio, "exit");
		// Layout presets glide the housings into place; none of them loses one.
		for (const preset of ["Teams", "Harness", "Flow"])
			await page.getByRole("button", { name: preset, exact: true }).click();
		await expect(page.locator(".agent")).toHaveCount(8);
		expect(
			await page.evaluate(() =>
				[...document.querySelectorAll(".react-flow__node")].some((n) => n.style.transform.includes("NaN")),
			),
		).toBe(false);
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
			page.getByRole("heading", { name: "Mesh offline." }),
		).toBeVisible();
		// Reload reconnects within the grace period, even after the fragment was scrubbed.
		await page.reload();
		await expect(
			page.getByRole("heading", { name: "Mesh offline." }),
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
