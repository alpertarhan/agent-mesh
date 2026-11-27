import type { EdgeProps } from "@xyflow/react";
import { bezier } from "./CableEdge";
import type { TraceType } from "./MeshBoard";

const none = { a: { x: 0, y: 0 }, b: { x: 0, y: 0 }, vertical: false, down: false, side: 1, tone: "" };

/** Who spawned whom: a faint dashed trace under the cables, so a quiet mesh still reads as a network. */
export function TraceEdge({ data }: EdgeProps<TraceType>) {
	const { a, b, vertical, down, tone } = data ?? none;
	return <path className={`trace ${tone}`} d={bezier(a, b, vertical, down)} />;
}
