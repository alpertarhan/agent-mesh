import { test, expect } from "@playwright/test";
import { spawn, execFileSync, type ChildProcess } from "node:child_process";
import { createConnection, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { mkdtempSync, rmSync, existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { once } from "node:events";
import { createInterface } from "node:readline";

/** A disposable mesh under a temporary HOME: the test never touches the user's own daemon, socket or config. */
function mesh() {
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
async function urlOf(studio: ChildProcess) {
	const lines = createInterface({ input: studio.stdout! });
	const [url] = await once(lines, "line");
	lines.close();
	return String(url);
}

test("watch a live mesh, read a thread in full and exit only Studio", async ({ page }, info) => {
	const m = mesh();
	try {
		const daemon = m.start(["daemon"]);
		await expect.poll(() => existsSync(m.sock)).toBeTruthy();
		const lead = await m.peer("lead", "Release lead", "pi");
		await lead("spawn", { session: { name: "Compiler" } });
		const dev = await m.peer("dev", "Compiler", "codex");
		await lead("spawn", { session: { name: "Reviewer" } });
		const review = await m.peer("review", "Reviewer", "omp");
		const rest: Record<string, Awaited<ReturnType<typeof m.peer>>> = {};
		for (const [i, n, h] of [
			["qa", "Test lab", "pi"],
			["docs", "Docs", "muse"],
			["bridge", "Bridge", "shell"],
			["ui", "Studio UI", "droid"],
			["ops", "Packaging", "shell"],
		])
			rest[i] = await m.peer(i, n, h);
		// Self-declared lead, no spawn: it groups with the spawned reports all the same.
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
		const studio = m.start(["studio", "-no-open"]);
		const faults: string[] = [];
		page.on("pageerror", (e) => faults.push(e.message));
		await page.goto(await urlOf(studio));
		const figure = (name: string) => page.locator(".figure").filter({ has: page.getByText(name, { exact: true }) });
		// Eight figures on the shelves, three rows on the tape, and history flies nothing.
		await expect(page.locator(".figure")).toHaveCount(8);
		await expect(page.locator(".row")).toHaveCount(3);
		await expect(page.locator(".note")).toHaveCount(0);
		// Two crews, each on a plank in its lead's colour: the lead and the three that report to it, then the four with no lead.
		await expect(page.locator(".shelf")).toHaveCount(1);
		await expect(page.locator(".crew")).toHaveCount(2);
		await expect(page.locator(".crew:not([data-solo]) .slot")).toHaveCount(4);
		await expect(page.locator(".figure[data-lead] .name")).toHaveText("Release lead");
		await expect(page.locator(".figure[aria-label*='under Release lead']")).toHaveCount(3);
		// The nameplate carries the task; the figure's label says the harness, the state and every tool in use.
		await expect(figure("Compiler")).toHaveAttribute("data-state", "busy");
		// Pointing at a figure raises a card with what its agent is doing and its latest messages; it leaves with the pointer.
		await figure("Compiler").hover();
		const card = page.getByRole("note", { name: "About Compiler" });
		await expect(card).toBeVisible();
		await expect(card).toContainText("tools: bash, read, edit");
		await expect(card.locator(".peek-list li")).toHaveCount(3);
		await page.mouse.move(2, 2);
		await expect(card).toBeHidden();
		await expect(figure("Compiler").locator(".line")).toHaveText("fix the build");
		await expect(figure("Compiler")).toHaveAttribute("aria-label", /^Compiler, dev, busy, codex, .*tools in use: bash, read, edit/);
		await expect(figure("Compiler").locator("svg")).toHaveAttribute("data-mood", "busy");
		await expect(figure("Studio UI")).toHaveAttribute("aria-label", /droid, .*tools in use: edit, grep/);
		await expect(figure("Studio UI").locator(".line")).toHaveCount(0);
		// A harness that reported nothing, like the lead here, shows no state in particular.
		await expect(figure("Release lead")).toHaveAttribute("data-state", "unknown");
		// The pass is clear: the one ask has its reply.
		await expect(page.locator(".pass")).toContainText("Nothing waits for you.");
		await expect(page.getByRole("button", { name: /needs? you/ })).toBeDisabled();
		expect(await page.locator("body").innerText()).not.toContain("TAIL-MARKER");
		await page.locator(".row.ask").click();
		const inspector = page.locator(".inspector");
		await expect(inspector).toContainText("TAIL-MARKER");
		await expect(inspector).toContainText("2 retained messages in this thread");
		// Show conversation narrows the tape to the pair, both ways, and the chip brings the rest back.
		await inspector.getByRole("button", { name: "Show conversation" }).click();
		await expect(page.locator(".row")).toHaveCount(2);
		await page.getByRole("button", { name: /Show every message/ }).click();
		await expect(page.locator(".row")).toHaveCount(3);
		await page.getByRole("button", { name: "Close details" }).click();
		// Enter on a focused figure opens its tray; Escape closes it and hands focus back.
		await figure("Release lead").focus();
		await page.keyboard.press("Enter");
		await expect(inspector.getByRole("heading", { name: "Release lead", exact: true })).toBeVisible();
		await expect(inspector.locator("dt", { hasText: "Reports" }).locator("+ dd")).toHaveText("Compiler (busy), Test lab (no signal), Reviewer (no signal)");
		await expect(figure("Release lead")).toHaveAttribute("aria-pressed", "true");
		await page.keyboard.press("Escape");
		await expect(inspector).toBeHidden();
		await expect(figure("Release lead")).toBeFocused();
		// A message accepted while the page is open flies to its receiver, lands there as a note, then joins the tape.
		await lead("send", { to: "docs", text: "live one" });
		const note = page.locator(".note");
		await expect(note).toHaveCount(1);
		await expect(note).toHaveAttribute("data-state", "hanging", { timeout: 6000 });
		await expect(note.locator(".who")).toHaveText("Release leadSent");
		await expect(note.locator(".prev")).toHaveText("live one");
		// The note hangs under the figure it is for, clear of its nameplate, and inside the board.
		const place = await page.evaluate(() => {
			const n = document.querySelector(".note")!.getBoundingClientRect();
			const d = document.querySelector<HTMLElement>(".board")!.getBoundingClientRect();
			const f = [...document.querySelectorAll<HTMLElement>(".figure")].find((e) => e.querySelector(".name")!.textContent === "Docs")!.getBoundingClientRect();
			return { dx: Math.abs((n.left + n.right) / 2 - (f.left + f.right) / 2), below: n.top - f.bottom, over: n.bottom - d.bottom };
		});
		expect(place.dx).toBeLessThan(160);
		expect(place.below).toBeGreaterThan(0);
		expect(place.over).toBeLessThan(0);
		await expect(page.locator(".row")).toHaveCount(4);
		await expect(page.locator(".row").first()).toContainText("live one");
		// Freeze holds the tape and the notes in the air; Resume applies what arrived meanwhile.
		await page.getByRole("button", { name: "Freeze", exact: true }).click();
		await lead("send", { to: "ops", text: "held one" });
		await expect(page.locator(".status")).toContainText("Frozen · 1 new since");
		await expect(page.locator(".row")).toHaveCount(4);
		await expect(note).toHaveCount(1);
		await page.getByRole("button", { name: "Freeze", exact: true }).click();
		await expect(page.locator(".row")).toHaveCount(5);
		await expect(note.filter({ hasText: "held one" })).toHaveCount(1);
		// An agent that reports it is waiting comes to the pass, with its reason, and can be shown alone.
		await rest.ui("observe", { presence: { state: "waiting", waiting_for: "a prompt" } });
		await expect(page.locator(".pass")).toContainText("Studio UI is waiting for a prompt");
		// It steps out of the line under an amber mark, and its nameplate says why.
		await expect(figure("Studio UI")).toHaveAttribute("data-state", "waiting");
		await expect(figure("Studio UI")).toHaveAttribute("data-out", "true");
		// The amber line also says for how long.
		await expect(figure("Studio UI").locator(".line")).toHaveText(/^a prompt · \d+s$/);
		await page.getByRole("button", { name: "1 needs you" }).click();
		await expect(page.locator(".figure[data-dim]")).toHaveCount(7);
		await page.keyboard.press("Escape");
		await expect(page.locator(".figure[data-dim]")).toHaveCount(0);
		await figure("Compiler").click();
		await expect(inspector.getByRole("heading", { name: "Compiler", exact: true })).toBeVisible();
		await expect(inspector).toContainText("codex");
		// The tray names the terminal commands; the copy key puts one on the clipboard. Studio itself sends nothing.
		await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
		await inspector.getByRole("button", { name: "Copy: agm inspect 'dev'" }).click();
		await expect(inspector.getByRole("button", { name: "Copy: agm inspect 'dev'" })).toHaveText("Copied");
		expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("agm inspect 'dev'");
		// The tray fades in; let it land before the capture.
		await page.waitForTimeout(600);
		await page.screenshot({ path: info.outputPath("live-tray.png") });
		await page.getByRole("button", { name: "Close details" }).click();
		await page.screenshot({ path: info.outputPath("live-desktop.png") });
		// The shelves can be arranged by state or by harness: named crews in a fixed order, every figure still on a plank.
		const arrange = page.getByRole("group", { name: "Arrange the shelves by" });
		await arrange.getByRole("button", { name: "State" }).click();
		await expect(page.locator(".shelf")).toHaveCount(1);
		await expect(page.locator(".crew .caption")).toHaveText(["Waiting", "Busy", "No signal"]);
		await expect(page.locator('.crew[data-caption="Waiting"] .figure')).toHaveCount(1);
		await arrange.getByRole("button", { name: "Harness" }).click();
		await expect(page.locator(".crew .caption")).toHaveText(["pi", "shell", "codex", "droid", "muse", "omp"]);
		await expect(page.locator('.crew[data-caption="shell"] .figure')).toHaveCount(2);
		// The arrangement stays as it was left: a reload finds it again.
		await page.reload();
		await expect(arrange.getByRole("button", { name: "Harness" })).toHaveAttribute("aria-pressed", "true");
		await expect(page.locator(".crew .caption")).toHaveText(["pi", "shell", "codex", "droid", "muse", "omp"]);
		await arrange.getByRole("button", { name: "Team" }).click();
		await expect(page.locator(".figure[data-lead] .name")).toHaveText("Release lead");
		// By the whole tree: a lead, each that reports to it or that it spawned, in one crew; a line runs from the lead to each.
		const tree = page.locator('.crew[aria-label="Release lead\'s tree"]');
		await arrange.getByRole("button", { name: "Tree" }).click();
		await expect(tree.locator(".name")).toHaveText(["Release lead", "Compiler", "Reviewer", "Test lab"]);
		// The lines lie on the board above the shelves, not in a crew.
		await expect(page.locator(".tie:not(.spawn)")).toHaveCount(1);
		await expect(page.locator(".tie.spawn")).toHaveCount(2);
		await arrange.getByRole("button", { name: "Team" }).click();
		// A crew folds behind its lead and opens again.
		const crew = page.locator(".crew").first();
		await crew.hover();
		await crew.locator(".fold").click();
		await expect(page.locator(".figure")).toHaveCount(5);
		await expect(crew.locator(".fold")).toHaveText("+3");
		await crew.locator(".fold").click();
		await expect(page.locator(".figure")).toHaveCount(8);
		// An agent can be pinned to a crew at the front of the first shelf, and unpinned again.
		await figure("Docs").click();
		await inspector.getByRole("button", { name: "Pin to the front shelf" }).click();
		await expect(page.locator(".shelf").first().locator(".crew").first()).toHaveAttribute("data-caption", "Pinned");
		await expect(page.locator('.crew[data-caption="Pinned"] .name')).toHaveText("Docs");
		await page.keyboard.press("Escape");
		await figure("Docs").click();
		await inspector.getByRole("button", { name: "Unpin from the front shelf" }).click();
		await expect(page.locator(".crew[data-caption]")).toHaveCount(0);
		await page.keyboard.press("Escape");
		// Night darkens the shelves and the nameplates; the notes stay white.
		await page.emulateMedia({ colorScheme: "dark" });
		await page.waitForTimeout(600);
		await page.screenshot({ path: info.outputPath("live-night.png") });
		// Without motion a note starts where it lands.
		await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
		await lead("send", { to: "bridge", text: "calm one" });
		await expect(note.filter({ hasText: "calm one" })).toHaveAttribute("data-state", "hanging");
		await expect(page.locator(".row")).toHaveCount(6);
		// An ask nobody has answered is taped in amber, says so, and comes to the pass beside the waiting agent.
		await rest.bridge("send", { to: "docs", text: "open ask", expects_reply: true, no_wait: true });
		await expect(page.locator('.note .paper[data-word="Awaiting reply"]')).toHaveCount(1);
		// It lands beside the note for Bridge, over it: the newer note takes the place and the older one gives way,
		// and one put away is still there, only hidden.
		await expect(page.locator(".note:not([data-gone])")).toHaveCount(1);
		await expect(note.filter({ hasText: "calm one" })).toHaveAttribute("data-gone", "true");
		await expect(page.locator(".pass")).toContainText("Docs has 1 ask unanswered");
		await expect(page.getByRole("button", { name: "2 need you" })).toBeEnabled();
		await page.waitForTimeout(1800);
		await page.screenshot({ path: info.outputPath("live-ask.png") });
		await expect(page.locator(".row")).toHaveCount(7);
		// A thread can be followed: who is talking, how much has been said and the newest word stay above the tape.
		await page.locator(".row.ask").last().click();
		await inspector.getByRole("button", { name: "Follow this thread" }).click();
		// It sits in the tape's own header, so the shelves keep their height.
		const strip = page.getByRole("status", { name: "Followed thread" });
		await expect(strip).toContainText("Compiler");
		await expect(strip).toContainText("Reviewer");
		await expect(strip).toContainText("2 messages");
		await review("send", { reply_to: ask.id, text: "second reply" });
		await expect(strip).toContainText("3 messages");
		await expect(strip).toContainText("second reply");
		await expect(page.locator(".row")).toHaveCount(8);
		await page.keyboard.press("Escape");
		await strip.locator(".follow-latest").click();
		await expect(inspector).toContainText("second reply");
		await inspector.getByRole("button", { name: "Stop following this thread" }).click();
		await expect(strip).toBeHidden();
		await page.keyboard.press("Escape");
		// Away from the tab for a while: what reached the tape, and who came to need someone, is told on return.
		const t0 = new Date();
		await page.clock.setFixedTime(t0);
		await page.evaluate(() => {
			Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
			Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" });
			document.dispatchEvent(new Event("visibilitychange"));
		});
		await lead("send", { to: "docs", text: "while away" });
		await expect(page.locator(".row")).toHaveCount(9);
		await page.clock.setFixedTime(t0.getTime() + 3 * 60_000);
		await page.evaluate(() => {
			Object.defineProperty(document, "hidden", { configurable: true, get: () => false });
			Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "visible" });
			document.dispatchEvent(new Event("visibilitychange"));
		});
		const told = page.getByRole("region", { name: "While you were away" });
		await expect(told).toContainText("Away 3m");
		await expect(told).toContainText("1 message arrived");
		await told.getByRole("button", { name: "Newest message" }).click();
		await expect(inspector).toContainText("while away");
		await page.keyboard.press("Escape");
		await told.getByRole("button", { name: "Dismiss" }).click();
		await expect(told).toBeHidden();
		// A narrow window stands three figures to a shelf and loses none of them.
		await page.setViewportSize({ width: 390, height: 844 });
		await expect
			.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
			.toBe(true);
		await expect(page.locator(".shelf")).toHaveCount(3);
		await expect(page.locator(".figure")).toHaveCount(8);
		await page.screenshot({ path: info.outputPath("live-mobile.png"), fullPage: true });
		// The key opens from the bar and says what each mark means.
		await page.getByLabel("What the board means").click();
		await expect(page.locator(".key-body")).toContainText("agm track");
		const exited = once(studio, "exit");
		await page.getByRole("button", { name: "Close Studio" }).click();
		await expect(page.getByRole("heading", { name: "Studio closed." })).toBeVisible();
		await exited;
		expect(daemon.exitCode).toBeNull();
		expect(execFileSync(m.bin, ["list", "-json"], { env: m.env, encoding: "utf8" })).toContain("Compiler");
		expect(faults).toEqual([]);
	} finally {
		await m.stop();
	}
});

test("an offline mesh stays asleep and closing the last tab exits Studio", async ({ page }) => {
	const m = mesh();
	const studio = m.start(["studio", "-no-open"]);
	const exited = once(studio, "exit");
	try {
		await page.goto(await urlOf(studio));
		await expect(page.getByRole("heading", { name: "Mesh offline." })).toBeVisible();
		await expect(page.locator(".figure")).toHaveCount(0);
		// Reload reconnects within the grace period, even after the fragment was scrubbed.
		await page.reload();
		await expect(page.getByRole("heading", { name: "Mesh offline." })).toBeVisible();
		await page.close();
		await expect.poll(() => studio.exitCode, { timeout: 12000 }).toBe(0);
		expect(existsSync(m.sock)).toBe(false);
	} finally {
		if (studio.exitCode === null && studio.signalCode === null) studio.kill();
		await exited;
		await m.stop();
	}
});
