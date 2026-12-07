// Measures how bodies survive the shells a harness runs agm in on Windows (issue #112, part 1).
// Run by the probe workflow: node shells.mjs <agm.exe>; agm must be on PATH as agm.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const agm = process.argv[2];
const bodies = ["/review done", "C:\\work\\a b", 'a "quoted" word', "ağ üç şık", "$HOME and $(echo x)", "--file=/x", "tick ` here"];
const shells = {
	"git bash": (cmd) => spawnSync("C:\\Program Files\\Git\\bin\\bash.exe", ["-c", cmd]),
	"powershell 5.1": (cmd) => spawnSync("powershell.exe", ["-NoProfile", "-Command", cmd]),
	pwsh: (cmd) => spawnSync("pwsh", ["-NoProfile", "-Command", cmd]),
	// A home Windows 11 decodes a native command's output with the OEM code page; this runner is set to UTF-8.
	"powershell 5.1, OEM 437 output": (cmd) => spawnSync("powershell.exe", ["-NoProfile", "-Command", "[Console]::OutputEncoding = [Text.Encoding]::GetEncoding(437); " + cmd]),
	// Output that passes through a PowerShell pipeline is decoded and encoded again.
	"powershell 5.1, OEM 437, inbox | Out-String": (cmd) => spawnSync("powershell.exe", ["-NoProfile", "-Command", "[Console]::OutputEncoding = [Text.Encoding]::GetEncoding(437); " + cmd + (cmd.endsWith(" inbox") ? " | Out-String" : "")]),
	"pwsh, inbox | Out-String": (cmd) => spawnSync("pwsh", ["-NoProfile", "-Command", cmd + (cmd.endsWith(" inbox") ? " | Out-String" : "")]),
	"powershell 5.1, OEM 857 output": (cmd) => spawnSync("powershell.exe", ["-NoProfile", "-Command", "[Console]::OutputEncoding = [Text.Encoding]::GetEncoding(857); " + cmd]),
};
const direct = (args, input) => spawnSync(agm, args, { input });
const hex = (s) => Buffer.from(s, "utf8").toString("hex");

for (const [s, n] of [["rx", "SessionStart"], ["tx", "SessionStart"]]) {
	const r = direct(["hook", "claude"], JSON.stringify({ session_id: s, hook_event_name: n }));
	if (r.status !== 0) throw new Error("register " + s + ": " + r.stderr);
}
const rx = direct(["-as", "rx", "whoami"]).stdout.toString().trim();
const state = path.join(os.homedir(), ".agent-mesh");
// The stored body, read from the daemon's journal and snapshot, not through a shell.
function stored(id) {
	const lines = fs.readFileSync(path.join(state, "state.log"), "utf8").split("\n").filter(Boolean);
	for (const l of lines) {
		const r = JSON.parse(l);
		if (r.msg?.id === id) return r.msg.body;
	}
	const snap = fs.existsSync(path.join(state, "state.json")) ? JSON.parse(fs.readFileSync(path.join(state, "state.json"), "utf8")) : { agents: {} };
	for (const a of Object.values(snap.agents)) for (const m of a.mail ?? []) if (m.id === id) return m.body;
	return undefined;
}
function readBack(out, id) {
	const lines = out.split(/\r?\n/);
	const i = lines.findIndex((l) => l.startsWith("agm message " + id + " "));
	if (i < 0) return undefined;
	const body = [];
	for (const l of lines.slice(i + 1)) {
		if (!l.startsWith("  ")) break;
		body.push(l.slice(2));
	}
	return body.join("\n");
}
const rows = [];
for (const [shell, run] of Object.entries(shells)) {
	for (const body of bodies) {
		const sent = run("agm -as tx send " + rx + " '" + body + "'");
		const out = sent.stdout.toString();
		const id = /^[0-9a-f]{16}$/.test(out.trim()) ? out.trim() : undefined;
		const got = id && stored(id);
		const inbox = run("agm -as rx inbox");
		const back = id && readBack(inbox.stdout.toString("utf8"), id);
		rows.push({ shell, body, sent: got === body ? "intact" : id ? "CHANGED: " + JSON.stringify(got) + " " + hex(got ?? "") : "FAILED: " + (sent.stderr.toString() + out).trim().slice(0, 200),
			read: back === got && got !== undefined ? "intact" : back === undefined ? "NOT FOUND: " + inbox.stdout.toString("utf8").slice(0, 200).replace(/\r?\n/g, " | ") + " " + inbox.stderr.toString().slice(0, 100) : "CHANGED: " + JSON.stringify(back) + " " + hex(back) });
	}
}
for (const r of rows) console.log([r.shell, JSON.stringify(r.body), "sent: " + r.sent, "read: " + r.read].join("\t"));

// Follow-up: the MSYS_NO_PATHCONV=1 prefix in each shell, and omp's way of running Git Bash
// (bash -l -c, its environment, no MSYS variables).
const follow = {
	"git bash, prefix": (b) => shells["git bash"]("MSYS_NO_PATHCONV=1 agm -as tx send " + rx + " '" + b + "'"),
	"omp-style bash -l -c": (b) => spawnSync("C:\\Program Files\\Git\\bin\\bash.exe", ["-l", "-c", "agm -as tx send " + rx + " '" + b + "'"], { env: { ...process.env, OMPCODE: "1", CLAUDECODE: "1", CI: "true", GIT_EDITOR: "true" } }),
	"powershell 5.1, prefix": (b) => shells["powershell 5.1"]("MSYS_NO_PATHCONV=1 agm -as tx send " + rx + " '" + b + "'"),
	"pwsh, prefix": (b) => shells.pwsh("MSYS_NO_PATHCONV=1 agm -as tx send " + rx + " '" + b + "'"),
};
for (const [name, run] of Object.entries(follow)) {
	for (const body of ["/review done", "--file=/x"]) {
		const r = run(body);
		const out = r.stdout.toString().trim();
		const id = /^[0-9a-f]{16}$/.test(out) ? out : undefined;
		const got = id && stored(id);
		console.log([name, JSON.stringify(body), id ? (got === body ? "intact" : "CHANGED: " + JSON.stringify(got)) : "FAILED: " + (r.stderr.toString() + out).replace(/\s+/g, " ").slice(0, 160)].join("\t"));
		direct(["-as", "rx", "inbox"]);
	}
}

