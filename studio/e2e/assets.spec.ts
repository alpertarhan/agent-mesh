import { test, expect, type Page } from "@playwright/test";
import { copyFileSync, existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { mesh, urlOf, type Mesh, type Rpc } from "./mesh";

/**
 * Renders the images the README shows: the header, with the shelves beside the wordmark, and Studio by day and by
 * night. A run leaves them under test-results; with AGM_ASSETS=1 it also replaces the committed files in docs/assets.
 * The same demo mesh serves them all: two crews mid-release.
 */

type Agent = { id: string; name: string; harness: string; lead?: string; state: string; tools?: string[]; task?: string };

const CAST: Agent[] = [
	{ id: "lead", name: "Release lead", harness: "pi", state: "busy", tools: ["edit"], task: "Cut the 0.9 release" },
	{ id: "compiler", name: "Compiler", harness: "codex", lead: "lead", state: "busy", tools: ["bash", "edit"], task: "Fix the build" },
	{ id: "reviewer", name: "Reviewer", harness: "omp", lead: "lead", state: "waiting", task: "Review the auth diff" },
	{ id: "docs", name: "Docs", harness: "claude", lead: "lead", state: "busy", tools: ["edit"], task: "Rework the README" },
	{ id: "bridge", name: "Bridge", harness: "crush", state: "busy", tools: ["read"], task: "Audit relay retries" },
	{ id: "ui", name: "Studio UI", harness: "droid", lead: "bridge", state: "busy", tools: ["edit", "grep"], task: "Align nameplates" },
	{ id: "lab", name: "Test lab", harness: "pi", lead: "bridge", state: "idle", task: "Run the race tests" },
	{ id: "pack", name: "Packaging", harness: "opencode", lead: "bridge", state: "idle", task: "Check the installer" },
];

async function seed(m: Mesh) {
	const rpc = Object.fromEntries(
		await Promise.all(CAST.map(async (a) => [a.id, await m.peer(a.id, a.name, a.harness)] as const)),
	) as Record<string, Rpc>;
	for (const a of CAST) {
		if (a.lead) await rpc[a.id]!("report_to", { lead: a.lead });
		if (a.task) await rpc[a.id]!("task", { task: { summary: a.task } });
	}
	// Presence goes stale after thirty seconds without a report, as a harness in a long tool call would.
	const observe = () =>
		Promise.all(
			CAST.map((a) =>
				rpc[a.id]!("observe", {
					presence: a.state === "waiting" ? { state: "waiting", waiting_for: "permission" } : { state: a.state, active_tools: a.tools ?? [] },
				}),
			),
		);
	await observe();
	const pulse = setInterval(() => void observe(), 10_000);
	return {
		/** Six messages, sent once the page is open so they fly and hang as notes. */
		async mail() {
			await rpc.lead!("send", { to: "docs", text: "The release notes draft is in docs/releases. Please check the upgrade steps." });
			const ask = await rpc.compiler!("send", { to: "reviewer", text: "Any blocking issues in the auth diff?", expects_reply: true, no_wait: true });
			await rpc.reviewer!("send", { reply_to: ask.id, text: "One blocker: the expired-token path still needs a test." });
			await rpc.bridge!("send", { to: "pack", text: "Does the installer verify the checksum on macOS?", expects_reply: true, no_wait: true });
			await rpc.ui!("send", { to: "lead", text: "The shelf layout holds at 14 agents." });
			await rpc.lead!("send", { to: "bridge", text: "The bridge changes are in the release notes." });
		},
		fly: (text: string) => rpc.bridge!("send", { to: "ui", text }),
		stop: () => clearInterval(pulse),
	};
}

type Rect = { x: number; y: number; width: number; height: number };

// Two screen pixels to the CSS pixel in this tab, so the shelves stay sharp once enlarged in the header.
test.use({ deviceScaleFactor: 2 });

/** The shelves, with the room above them where a plane arcs and below where a note hangs. */
async function shelves(page: Page): Promise<Rect> {
	return page.evaluate(() => {
		const rows = [...document.querySelectorAll(".shelf")].map((e) => e.getBoundingClientRect());
		const stage = document.querySelector(".stage")!.getBoundingClientRect();
		const of = (f: (r: DOMRect) => number, pick: Math["min"] | Math["max"]) => pick(...rows.map(f));
		const top = Math.max(stage.top, of((r) => r.top, Math.min) - 44);
		const bottom = Math.min(stage.bottom, of((r) => r.bottom, Math.max) + 54);
		return { x: of((r) => r.left, Math.min), y: top, width: of((r) => r.right, Math.max) - of((r) => r.left, Math.min), height: bottom - top };
	});
}

/** The frame of a flight in which the plane is highest, at the top of its arc with its trail behind it. */
async function apex(page: Page, clip: Rect, fly: () => Promise<unknown>) {
	// Read through the page: a locator would wait for the plane to come back once it has landed.
	const top = () => page.evaluate(() => document.querySelector(".plane .dart")?.getBoundingClientRect().top ?? null);
	await fly();
	await expect.poll(top).not.toBeNull();
	let best: Buffer | undefined, high = Infinity;
	for (let y = await top(); y !== null; y = await top()) {
		const png = await page.screenshot({ clip });
		if (y < high) [best, high] = [png, y];
	}
	expect(best).toBeDefined();
	return best!;
}

const font = (file: string) =>
	`data:font/woff2;base64,${readFileSync(resolve("node_modules/@fontsource-variable", file)).toString("base64")}`;

/** The brand mark of Studio's bar. */
const MARK = `<svg viewBox="0 0 24 24" width="40" height="40" aria-hidden="true">
	<path d="M6.5 6.5 10 10M17.5 6.5 14 10M6.5 17.5 10 14M17.5 17.5 14 14" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
	<rect x="9" y="9" width="6" height="6" rx="1.6" fill="currentColor" /><rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1.2" fill="currentColor" /><rect x="17" y="2.5" width="4.5" height="4.5" rx="1.2" fill="currentColor" /><rect x="2.5" y="17" width="4.5" height="4.5" rx="1.2" fill="currentColor" /><rect x="17" y="17" width="4.5" height="4.5" rx="1.2" fill="currentColor" />
	<circle cx="8.1" cy="8.1" r="1.7" fill="#e3a94f" /><circle cx="15.9" cy="15.9" r="1.7" fill="#c8321e" />
</svg>`;

/** Studio's own palette, by day and by night. */
const PALETTE = {
	light: { ground: "#f7f9fc", ink: "#17314b", ink2: "#566583", mark: "#1c3a60", sheet: "#ffffff", rule: "#c3d0e3", blue: "#315ccb" },
	dark: { ground: "#0e1727", ink: "#e8eef8", ink2: "#a9b7ce", mark: "#dfe8f6", sheet: "#1a2942", rule: "#344764", blue: "#7da2f4" },
};

/** The wordmark and one sentence beside a picture of the shelves, a little enlarged, 1200 by 630. */
function banner(shot: string, width: number, night: boolean) {
	const c = night ? PALETTE.dark : PALETTE.light;
	return `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><style>
@font-face { font-family: Geist; font-weight: 100 900; src: url(${font("geist/files/geist-latin-wght-normal.woff2")}) format("woff2"); }
@font-face { font-family: "Geist Mono"; font-weight: 100 900; src: url(${font("geist-mono/files/geist-mono-latin-wght-normal.woff2")}) format("woff2"); }
html, body { margin: 0; width: 1200px; height: 630px; overflow: hidden; }
body { position: relative; background: ${c.ground}; color: ${c.ink}; font: 400 16px/1.5 Geist, system-ui, sans-serif; -webkit-font-smoothing: antialiased; }
.copy { position: absolute; left: 72px; top: 50%; width: 384px; transform: translateY(-50%); }
.brand { display: flex; align-items: center; gap: 10px; }
.brand svg { flex: none; color: ${c.mark}; }
.brand b { font-size: 44px; font-weight: 700; letter-spacing: -0.04em; line-height: 1; }
h1 { margin: 22px 0 12px; font-size: 31px; font-weight: 600; letter-spacing: -0.03em; line-height: 1.15; }
p { margin: 0; color: ${c.ink2}; font-size: 16.5px; }
.harnesses { margin-top: 14px; font-size: 13.5px; }
.install { display: inline-flex; align-items: center; gap: 10px; margin-top: 24px; white-space: nowrap; padding: 10px 14px; border: 1px solid ${c.rule}; border-radius: 10px; background: ${c.sheet}; font: 500 13.5px/1 "Geist Mono", ui-monospace, monospace; }
.install i { color: ${c.blue}; font-style: normal; font-weight: 600; }
img { position: absolute; right: 48px; top: 50%; width: ${width}px; transform: translateY(-50%); }
</style></head><body>
<div class="copy">
	<div class="brand">${MARK}<b>agent-mesh</b></div>
	<h1>Local agents. Connected.</h1>
	<p>Claude Code asks Codex for a review, pi sends OpenCode an update: coding agents on one machine, talking over a local Unix socket. One Go binary, no hosted service.</p>
	<p class="harnesses">Claude&nbsp;Code · Codex · pi · OpenCode · omp · crush · Muse&nbsp;Code · Droid · Antigravity · Grok&nbsp;Build</p>
	<span class="install"><i>$</i>brew install alpertarhan/tap/agent-mesh</span>
</div>
<img src="${shot}" alt="">
</body></html>`;
}

test("render the README images from a demo mesh", async ({ page, browser }, info) => {
	const m = mesh();
	try {
		m.start(["daemon"]);
		await expect.poll(() => existsSync(m.sock)).toBeTruthy();
		const demo = await seed(m);
		const studio = m.start(["studio", "-no-open"]);
		const url = await urlOf(studio);
		const schemes = [["light", "light"], ["dark", "dark"]] as const;
		// Two tabs: this one for the shelves, and one at the 1440 by 900 Studio is read at, by day and by night.
		const wide = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1.5 });
		const shot = await wide.newPage();
		await page.goto(url);
		await shot.goto(url);
		await expect(page.locator(".figure")).toHaveCount(CAST.length);
		// Retained history never flies: the mail is sent with both tabs open, and hangs for twenty seconds.
		await demo.mail();
		for (const tab of [page, shot]) await expect(tab.locator(".note[data-state='hanging']")).toHaveCount(6, { timeout: 8000 });
		for (const [name, scheme] of schemes) {
			await shot.emulateMedia({ colorScheme: scheme });
			await shot.waitForTimeout(700);
			await shot.screenshot({ path: info.outputPath(`studio-${name}.png`) });
		}
		await wide.close();
		// A narrow window stacks the two crews on their own shelves, each wide enough to read beside the wordmark.
		await page.setViewportSize({ width: 640, height: 1100 });
		await expect(page.locator(".shelf")).toHaveCount(2);
		await page.waitForTimeout(900);
		const clip = await shelves(page);
		const header = await page.context().newPage();
		await header.setViewportSize({ width: 1200, height: 630 });
		for (const [name, scheme] of schemes) {
			await page.emulateMedia({ colorScheme: scheme });
			await page.waitForTimeout(700);
			const flight = await apex(page, clip, () => demo.fly("Relay retries are idempotent now."));
			await header.setContent(banner(`data:image/png;base64,${flight.toString("base64")}`, Math.round(clip.width * 1.12), scheme === "dark"));
			await header.evaluate(() => document.fonts.ready);
			await header.screenshot({ path: info.outputPath(name === "light" ? "header.png" : `header-${name}.png`) });
		}
		const files = ["header.png", "header-dark.png", "studio-light.png", "studio-dark.png"];
		if (process.env.AGM_ASSETS) for (const name of files) copyFileSync(info.outputPath(name), resolve("../docs/assets", name));
	} finally {
		await m.stop();
	}
});
