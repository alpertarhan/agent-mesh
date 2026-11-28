import type { EdgeProps } from "@xyflow/react";
import type { TraceData, TraceType } from "./MeshBoard";

const none: TraceData = { d: "", exits: [0, 180], vertical: false, tone: "" };

/** Who spawned whom: a faint dashed trace under the cables, so a quiet mesh still reads as a network. */
export function TraceEdge({ data }: EdgeProps<TraceType>) {
	const { d, tone } = data ?? none;
	return <path className={`trace ${tone}`} d={d} />;
}
