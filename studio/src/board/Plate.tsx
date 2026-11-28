import type { NodeProps } from "@xyflow/react";
import type { PlateType } from "./MeshBoard";

/** The harness and its count, over one Harness column. */
export function Plate({ data }: NodeProps<PlateType>) {
	return (
		<div className="plate">
			{data.label} · <b>{data.count}</b>
		</div>
	);
}
