#!/usr/bin/env node
// Runs the prebuilt binary placed in dist/ by the release workflow.
// No install scripts, so it works with npm, pnpm and bun.
// shortcut: one package with every platform; split into per-platform
// optionalDependencies if the download size matters.
const { spawnSync } = require("node:child_process");
const { chmodSync } = require("node:fs");
const path = require("node:path");

const ext = process.platform === "win32" ? ".exe" : "";
// Windows 11 on Arm runs x64 code under emulation.
const bin = path.join(__dirname, "..", "dist", `agm-${process.platform}-${ext && process.arch === "arm64" ? "x64" : process.arch}${ext}`);
try {
	chmodSync(bin, 0o755);
} catch {}
const r = spawnSync(bin, process.argv.slice(2), { stdio: "inherit" });
if (r.error) {
	console.error(`agm: no prebuilt binary for ${process.platform}-${process.arch} (${r.error.message})`);
	process.exit(1);
}
process.exit(r.status ?? 1);
