import {
	Background,
	BackgroundVariant,
	Panel,
	ReactFlow,
	useNodesState,
	useReactFlow,
	type Edge,
	type Node,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { useEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { Arrow, IconArrange, IconFit } from "../icons";
import { NODE_H, NODE_W, arrange, port, type Cable, type Pt } from "../layout";
import { stateOf, type Kind, type Selection, type Session, type Snapshot, type Traffic } from "../model";
import { AgentNode } from "./AgentNode";
import { CableEdge } from "./CableEdge";
import { usePulses, type Pulse } from "./usePulses";

export type AgentType = Node<{ session: Session; dim: boolean }, "agent">;
export type CableData = {
	a: Pt;
	b: Pt;
	/** the cable leaves through the top or bottom jacks */
	vertical: boolean;
	down: boolean;
	cable: Cable;
	tone: "" | "hot" | "dim";
	pulses: Pulse[];
	names: Record<string, string>;
	onPick: (id: string) => void;
};
export type CableType = Edge<CableData, "cable">;
type FlowProps = ComponentProps<typeof ReactFlow<AgentType, CableType>>;
/** Dragged housings stay where the user put them; Arrange returns to the automatic layout. */
const POSITION_KEY = "studio.positions";
const nodeTypes = { agent: AgentNode };
const edgeTypes = { cable: CableEdge };
const count = (c: Cable, k: Kind) =>
	k === "ask" ? c.asks : k === "reply" ? c.replies : c.sends;
const positions = (): Record<string, Pt> => {
	try {
		return JSON.parse(localStorage.getItem(POSITION_KEY) ?? "{}") ?? {};
	} catch {
		return {};
	}
};

type Props = {
	/** on screen */
	snapshot: Snapshot | null;
	/** newest, undelayed: pulses leave from here */
	inflow: Traffic[];
	links: Cable[];
	/** false while held or offline: nothing travels */
	flowing: boolean;
	selection: Selection;
	query: string;
	filter: "all" | Kind;
	onSelect: (s: Selection) => void;
};

export function MeshBoard({ snapshot, inflow, links, flowing, selection, query, filter, onSelect }: Props) {
	const rf = useReactFlow();
	const [nodes, setNodes, onNodesChange] = useNodesState<AgentType>([]);
	const [hover, setHover] = useState<{ type: "agent"; id: string } | { type: "cable"; key: string } | null>(null);
	const [far, setFar] = useState(false);
	const pulses = usePulses(inflow, links, flowing);
	const sessions = useMemo(() => snapshot?.sessions, [snapshot]);
	const traffic = useMemo(() => snapshot?.traffic ?? [], [snapshot]);
	const byId = useMemo(() => new Map(sessions?.map((s) => [s.id, s] as const)), [sessions]);

	useEffect(() => {
		if (!sessions) {
			setNodes([]);
			return;
		}
		const auto = arrange(sessions, links);
		const saved = positions();
		setNodes((prev) => {
			const kept = new Map(prev.map((n) => [n.id, n] as const));
			for (const s of sessions)
				if (!kept.has(s.id))
					kept.set(s.id, {
						id: s.id,
						type: "agent",
						position: saved[s.id] ?? auto.get(s.id) ?? { x: 0, y: 0 },
						ariaLabel: s.name || s.id,
						data: { session: s, dim: false },
					});
			return sessions.map((s) => kept.get(s.id)!);
		});
	}, [sessions, links, setNodes]);

	// Housings have fixed sizes, so the view is fitted from their boxes, not from measurements.
	const frame = useRef<HTMLDivElement>(null);
	const touched = useRef(false);
	const latest = useRef(nodes);
	latest.current = nodes;
	const fit = (duration = 0, list: { position: Pt }[] = latest.current) => {
		const box = frame.current;
		if (!box || !list.length) return;
		touched.current = false;
		const xs = list.map((n) => n.position.x),
			ys = list.map((n) => n.position.y);
		const minX = Math.min(...xs),
			minY = Math.min(...ys),
			w = Math.max(...xs) + NODE_W - minX,
			h = Math.max(...ys) + NODE_H - minY;
		// Room above and below for the tags that ride the cables.
		const zoom = Math.min(1.25, (box.clientWidth * 0.9) / w, (box.clientHeight - 90) / h);
		void rf.setViewport(
			{
					x: box.clientWidth / 2 - (minX + w / 2) * zoom,
					y: box.clientHeight / 2 - (minY + h / 2) * zoom,
					zoom,
			},
			{ duration },
		);
	};
	const populated = nodes.length > 0;
	useEffect(() => {
		if (populated) requestAnimationFrame(() => fit());
	}, [populated]);
	// The board keeps fitting while the user has not panned or zoomed, also when the
	// inspector opens or the window changes shape.
	useEffect(() => {
		const box = frame.current;
		if (!box) return;
		const observer = new ResizeObserver(() => {
			if (!touched.current) fit(250);
		});
		observer.observe(box);
		return () => observer.disconnect();
	}, []);

	// When an agent starts or stops carrying traffic, housings nobody has dragged
	// glide to the ring they belong on.
	const wiring = [...new Set(links.flatMap((l) => [l.a, l.b]))].sort().join("\u0000");
	const knownWiring = useRef<string | null>(null);
	useEffect(() => {
		const before = knownWiring.current;
		knownWiring.current = wiring;
		if (before === null || before === wiring || !sessions) return;
		const saved = positions();
		const auto = arrange(sessions, links);
		const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
		const from = new Map(nodes.map((n) => [n.id, n.position] as const));
		const to = new Map(
			nodes.filter((n) => !saved[n.id]).map((n) => [n.id, auto.get(n.id) ?? n.position] as const),
		);
		if (!touched.current) fit(600, nodes.map((n) => ({ position: to.get(n.id) ?? n.position })));
		const start = performance.now();
		const step = () => {
			const t = calm ? 1 : Math.min(1, (performance.now() - start) / 600);
			const ease = 1 - Math.pow(1 - t, 4);
			setNodes((ns) =>
				ns.map((n) => {
					const p = from.get(n.id),
						q = to.get(n.id);
					return p && q
						? { ...n, position: { x: p.x + (q.x - p.x) * ease, y: p.y + (q.y - p.y) * ease } }
						: n;
				}),
			);
			if (t < 1) requestAnimationFrame(step);
		};
		step();
	}, [wiring]);

	/** The agents a selection or hover throws light on. */
	const focus = useMemo(() => {
		const target = hover ?? selection;
		if (target?.type === "agent") return new Set([target.id]);
		if (target?.type === "message") {
			const m = traffic.find((t) => t.id === target.id);
			return m ? new Set([m.from, m.to]) : null;
		}
		if (target?.type === "cable") {
			const c = links.find((l) => l.key === target.key);
			return c ? new Set([c.a, c.b]) : null;
		}
		return null;
	}, [hover, selection, traffic, links]);
	const q = query.trim().toLowerCase();
	const dimmed = useMemo(() => {
		const out = new Set<string>();
		if (!sessions || (!focus && !q)) return out;
		for (const s of sessions) {
			const found =
				!q ||
				(s.name ?? s.id).toLowerCase().includes(q) ||
				s.id.toLowerCase().includes(q) ||
				traffic.some(
					(t) =>
						(t.from === s.id || t.to === s.id) &&
						!!t.preview?.toLowerCase().includes(q),
				);
			if ((focus && !focus.has(s.id)) || !found) out.add(s.id);
		}
		return out;
	}, [sessions, focus, q, traffic]);

	const edges = useMemo<CableType[]>(() => {
		const at = new Map(nodes.map((n) => [n.id, n.position] as const));
		const names: Record<string, string> = {};
		for (const n of nodes) names[n.id] = n.data.session.name || n.id;
		return links.flatMap((c): CableType[] => {
			const pa = at.get(c.a),
				pb = at.get(c.b);
			if (!pa || !pb) return [];
			const dx = pb.x - pa.x,
				dy = pb.y - pa.y;
			// A cable leaves through the side that faces the other housing.
			const vertical = Math.abs(dy) > Math.abs(dx) * 1.15;
			const a = vertical
				? port(pa, dy > 0 ? "bottom" : "top")
				: port(pa, dx >= 0 ? "right" : "left");
			const b = vertical
				? port(pb, dy > 0 ? "top" : "bottom")
				: port(pb, dx >= 0 ? "left" : "right");
			const tone =
				focus
					? focus.has(c.a) || focus.has(c.b)
						? "hot"
						: "dim"
					: q
						? dimmed.has(c.a) && dimmed.has(c.b)
							? "dim"
							: ""
						: filter !== "all" && !count(c, filter)
							? "dim"
							: "";
			return [
				{
					id: c.key,
					type: "cable",
					source: c.a,
					target: c.b,
					sourceHandle: "out",
					targetHandle: "in",
					selected: selection?.type === "cable" && selection.key === c.key,
					interactionWidth: 0,
					data: {
						a,
						b,
						vertical,
						down: dy > 0,
						cable: c,
						tone,
						pulses: pulses.filter((p) => p.key === c.key),
						names,
						onPick: (id: string) => onSelect({ type: "message", id }),
					},
				},
			];
		});
	}, [nodes, links, focus, q, dimmed, filter, selection, pulses, onSelect]);

	const view = useMemo<AgentType[]>(
		() =>
			nodes.map((n) => {
				const session = byId.get(n.id) ?? n.data.session;
				const name = session.name || n.id;
				return {
					...n,
					selected: selection?.type === "agent" && selection.id === n.id,
					ariaLabel: `${name}, ${session.harness ?? "agent"}, ${stateOf(session)}, ${session.queued} queued`,
					data: { session, dim: dimmed.has(n.id) },
				};
			}),
		[nodes, byId, selection, dimmed],
	);

	const onNodeClick: FlowProps["onNodeClick"] = (_, n) => onSelect({ type: "agent", id: n.id });
	const onEdgeClick: FlowProps["onEdgeClick"] = (_, e) => onSelect({ type: "cable", key: e.id });
	const onMoveEnd: FlowProps["onMoveEnd"] = (event, viewport) => {
		// A null event means the view moved by fitting, not by the user.
		if (event) touched.current = true;
		setFar(viewport.zoom < 0.5);
	};
	const arrangeAll = () => {
		localStorage.removeItem(POSITION_KEY);
		if (!sessions) return;
		const auto = arrange(sessions, links);
		setNodes((ns) => ns.map((n) => ({ ...n, position: auto.get(n.id) ?? n.position })));
		requestAnimationFrame(() => fit(350));
	};

	return (
		<div ref={frame} className="board" data-zoom={far ? "far" : undefined}>
			<ReactFlow<AgentType, CableType>
				nodes={view}
				edges={edges}
				nodeTypes={nodeTypes}
				edgeTypes={edgeTypes}
				onNodesChange={onNodesChange}
				onNodeClick={onNodeClick}
				onEdgeClick={onEdgeClick}
				onPaneClick={() => onSelect(null)}
				onNodeMouseEnter={(_, n) => setHover({ type: "agent", id: n.id })}
				onNodeMouseLeave={() => setHover(null)}
				onEdgeMouseEnter={(_, e) => setHover({ type: "cable", key: e.id })}
				onEdgeMouseLeave={() => setHover(null)}
				onNodeDragStop={(_, n) => {
					localStorage.setItem(POSITION_KEY, JSON.stringify({ ...positions(), [n.id]: n.position }));
				}}
				onMoveEnd={onMoveEnd}
				minZoom={0.15}
				maxZoom={2.2}
				nodesConnectable={false}
				zoomOnDoubleClick={false}
				selectNodesOnDrag={false}
				nodeDragThreshold={4}
				deleteKeyCode={null}
			>
				<Background variant={BackgroundVariant.Dots} gap={26} size={1.5} color="#244f68" />
				<Panel position="top-right" className="board-tools">
					<button type="button" className="btn" onClick={() => fit(350)}>
						<IconFit /> Fit
					</button>
					<button type="button" className="btn" onClick={arrangeAll}>
						<IconArrange /> Arrange
					</button>
				</Panel>
				<Panel position="bottom-left" className="legend">
					<span><i className="dot" data-kind="ask" />ask</span>
					<span><i className="dot" data-kind="reply" />reply</span>
					<span><i className="dot" data-kind="send" />send</span>
					<span className="legend-note"><Arrow /> a message in flight</span>
				</Panel>
			</ReactFlow>
		</div>
	);
}
