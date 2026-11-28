import type { NodeProps } from "@xyflow/react";
import { harnessKey } from "./finish";
import { Badge } from "./Badges";
import type { RackType } from "./MeshBoard";

/** One harness's rack: the frame the housings stand in. It lies under the cables. */
export function RackFrame({ data }: NodeProps<RackType>) {
	return <div className="rack" data-dim={data.dim || undefined} />;
}

/** Its faceplate: badge, engraved name, how many agents, and what they report. It lies over the cables, so they pass under it. */
export function RackPlate({ data }: NodeProps<RackType>) {
	const { rack, busy, waiting, quiet } = data;
	const key = harnessKey(rack.label === "unknown" ? undefined : rack.label);
	const name = key === "unknown" ? rack.label : key;
	return (
		<div className="faceplate" data-dim={data.dim || undefined}>
			<div>
				<p className="plate-name">
					<Badge harness={rack.label === "unknown" ? undefined : rack.label} />
					<span className="engrave" title={name}>{name}</span>
					<span className="plate-total">
						{rack.count} {rack.count === 1 ? "agent" : "agents"}
					</span>
				</p>
				<p className="plate-counts">
					<span data-n={busy || undefined} data-kind="busy" title="Busy (agm observe)">
						<b>{busy}</b> busy
					</span>
					<span data-n={waiting || undefined} data-kind="waiting" title="Waiting for someone (agm observe)">
						<b>{waiting}</b> waiting
					</span>
					<span data-n={quiet || undefined} data-kind="quiet" title="Not reporting (the display says no signal): connected without a fresh report, or not connected (agm list)">
						<b>{quiet}</b> not reporting
					</span>
				</p>
			</div>
		</div>
	);
}
