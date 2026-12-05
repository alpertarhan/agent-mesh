// Embedded into each standalone adapter by the installer; no runtime dependency.
const MESH_CONTEXT_MAX = TEXT.messageMax; // UTF-8 bytes, including metadata and all hints
const meshBytes = (text) => Buffer.byteLength(String(text), "utf8");

function meshCutUtf8(text, maxBytes) {
	const bytes = Buffer.from(String(text), "utf8");
	if (bytes.length <= maxBytes) return String(text);
	let end = Math.max(0, maxBytes);
	while (end > 0 && (bytes[end] & 0xc0) === 0x80) end--;
	return bytes.subarray(0, end).toString("utf8");
}

// Reserve trust/retrieval/reply text first, then whole blocks (reference paths),
// which are included intact or omitted; the body is cut at TEXT.bodyMax and attachments
// fill what is left, so a long body never crowds out a path. Headings never appear partially.
function meshContext(prefix, blocks, suffix, fullHint, maxBytes = MESH_CONTEXT_MAX) {
	let left = maxBytes - meshBytes(prefix + suffix + fullHint);
	if (left < 0) {
		const notice = `[agent-mesh]\n${TEXT.frame}\nMessage preview omitted: metadata exceeds its budget.`;
		const fallback = notice + fullHint + suffix;
		return meshBytes(fallback) <= maxBytes ? fallback : notice + " Inspect mesh history/inbox before responding or acting.";
	}
	const marker = "… (truncated)";
	let output = prefix;
	let cut = false;
	const kept = new Set();
	for (const block of blocks) {
		const size = meshBytes(String(block.header ?? "") + String(block.text ?? ""));
		if (block.whole && size <= left) {
			kept.add(block);
			left -= size;
		}
	}
	for (const block of blocks) {
		const header = String(block.header ?? "");
		const text = String(block.text ?? "");
		if (kept.has(block)) {
			output += header + text;
			continue;
		}
		const size = meshBytes(header + text);
		const room = block.header ? left : Math.min(left, TEXT.bodyMax); // no header: the body
		let shown = header + text;
		if (block.whole || size > room) {
			cut = true;
			const textRoom = room - meshBytes(header + marker);
			shown = !block.whole && textRoom > 0 ? header + meshCutUtf8(text, textRoom) + marker : "";
		}
		output += shown;
		left -= meshBytes(shown);
	}
	return output + (cut ? fullHint : "") + suffix;
}
