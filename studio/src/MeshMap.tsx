import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  BaseEdge,
  EdgeLabelRenderer,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  useNodesInitialized,
  type Edge,
  type EdgeProps,
  type Node,
  type NodeProps,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import "./map.css";
import type { Session, Traffic } from "./model.ts";
import { bundleKey, bundleTraffic, layoutForest, type Kind } from "./layout.ts";

interface Props {
  sessions: Session[];
  traffic: Traffic[];
  focus: string | null;
  threadIds: Set<string> | null;
  onSession: (id: string) => void;
  onTraffic: (id: string) => void;
  onClear: () => void;
  paused: boolean;
}

interface StationData extends Record<string, unknown> {
  id: string;
  title: string;
  sub: string;
  live: boolean;
  queued: number;
  selected: boolean;
  dim: boolean;
  onPick: (id: string) => void;
}
interface RouteData extends Record<string, unknown> {
  kind: Kind;
  label: string;
  aria: string;
  latestId: string;
  dim: boolean;
  fresh: boolean;
  onPick: (id: string) => void;
}
type StationNode = Node<StationData, "station">;
type RouteEdge = Edge<RouteData, "route">;

const COLOR: Record<Kind, string> = {
  ask: "#f2b24c",
  reply: "#6fe0b0",
  send: "#6cb8f0",
};
const NODE_W = 240;
const NODE_H = 56;
const FRESH_MS = 2600;
const MAX_NAME = 40;

const Station = memo(function Station({ data }: NodeProps<StationNode>) {
  const cls = [
    "station",
    data.live ? "is-live" : "is-absent",
    data.selected ? "is-selected" : "",
    data.dim ? "is-dim" : "",
  ].join(" ");
  return (
    <div className={cls}>
      <Handle
        id="in"
        type="target"
        position={Position.Left}
        className="h"
        style={{ left: 0, top: NODE_H / 2 }}
      />
      <Handle
        id="out"
        type="source"
        position={Position.Right}
        className="h"
        style={{ right: 0, top: NODE_H / 2 }}
      />
      <Handle
        id="ct"
        type="target"
        position={Position.Left}
        className="h"
        style={{ left: 11, top: NODE_H / 2 }}
      />
      <Handle
        id="cs"
        type="source"
        position={Position.Right}
        className="h"
        style={{ left: 11, top: NODE_H / 2 }}
      />
      <button
        type="button"
        className="station-btn nodrag nopan"
        aria-pressed={data.selected}
        aria-label={`Session ${data.title}, ${data.live ? "live" : "absent"}${data.queued ? `, ${data.queued} queued` : ""}`}
        onClick={() => data.onPick(data.id)}
      >
        <span className="marker" aria-hidden="true" />
        <span className="txt">
          <span className="nm">{data.title}</span>
          <span className="sb">{data.sub}</span>
        </span>
        {data.queued > 0 && (
          <span className="q" aria-hidden="true">
            {data.queued}
          </span>
        )}
      </button>
    </div>
  );
});

const Route = memo(function Route({
  sourceX,
  sourceY,
  targetX,
  targetY,
  data,
  markerEnd,
}: EdgeProps<RouteEdge>) {
  if (!data) return null;
  const dx = targetX - sourceX,
    dy = targetY - sourceY;
  const len = Math.hypot(dx, dy) || 1;
  const ux = dx / len,
    uy = dy / len;
  const tx = targetX - ux * 16,
    ty = targetY - uy * 16; // stop at the marker rim
  const sx = sourceX + ux * 12,
    sy = sourceY + uy * 12;
  const off = Math.min(46, 14 + len * 0.1);
  const mx = (sx + tx) / 2 - uy * off * 2,
    my = (sy + ty) / 2 + ux * off * 2;
  const lx = 0.25 * sx + 0.5 * mx + 0.25 * tx,
    ly = 0.25 * sy + 0.5 * my + 0.25 * ty;
  const cls = `route k-${data.kind}${data.dim ? " is-dim" : ""}${data.fresh ? " is-fresh" : ""}`;
  return (
    <g className={cls}>
      <BaseEdge
        path={`M${sx},${sy} Q${mx},${my} ${tx},${ty}`}
        markerEnd={markerEnd}
        className="route-path"
      />
      <EdgeLabelRenderer>
        <button
          type="button"
          className={`route-label k-${data.kind}${data.dim ? " is-dim" : ""}${data.fresh ? " is-fresh" : ""} nodrag nopan`}
          style={{
            transform: `translate(-50%,-50%) translate(${lx}px,${ly}px)`,
          }}
          aria-label={data.aria}
          onClick={() => data.onPick(data.latestId)}
        >
          {data.fresh && <span className="new">new</span>}
          {data.label}
        </button>
      </EdgeLabelRenderer>
    </g>
  );
});

const nodeTypes = { station: Station };
const edgeTypes = { route: Route };

function Inner({
  sessions,
  traffic,
  focus,
  threadIds,
  onSession,
  onTraffic,
  onClear,
  paused,
}: Props) {
  const rf = useReactFlow();
  const cb = useRef({ onSession, onTraffic, onClear });
  cb.current = { onSession, onTraffic, onClear };
  const pickSession = useCallback((id: string) => cb.current.onSession(id), []);
  const pickTraffic = useCallback((id: string) => cb.current.onTraffic(id), []);

  // positions depend only on ids + parents, so a poll with unchanged topology moves nothing
  const topoKey = useMemo(
    () =>
      sessions
        .map((s) => s.id + ">" + (s.parent ?? ""))
        .sort()
        .join("\n"),
    [sessions],
  );
  const forest = useMemo(
    () => layoutForest(sessions),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [topoKey],
  );
  const known = useMemo(() => new Set(forest.pos.keys()), [forest]);
  const { bundles, omitted, hidden } = useMemo(
    () => bundleTraffic(traffic, known),
    [traffic, known],
  );

  // pulse only rows that appear after the first render, never the initial backlog
  const seen = useRef<Set<string> | null>(null);
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  const [fresh, setFresh] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    if (!seen.current) {
      seen.current = new Set(traffic.map((t) => t.id));
      return;
    }
    const keys = new Set<string>();
    for (const t of traffic) {
      if (seen.current.has(t.id)) continue;

      keys.add(bundleKey(t.from, t.to));
    }
    seen.current = new Set(traffic.map((t) => t.id));
    if (paused || !keys.size) return;
    setFresh((p) => new Set([...p, ...keys]));
    const h = setTimeout(() => {
      timers.current.delete(h);
      setFresh((p) => {
        const n = new Set(p);
        keys.forEach((k) => n.delete(k));
        return n;
      });
    }, FRESH_MS);
    timers.current.add(h);
  }, [traffic, paused]);
  useEffect(
    () => () => {
      timers.current.forEach(clearTimeout);
    },
    [],
  );

  const bySession = useMemo(
    () => new Map(sessions.map((s) => [s.id, s])),
    [sessions],
  );
  const live = useMemo(() => {
    const near = new Set<string>();
    if (focus) {
      near.add(focus);
      for (const e of forest.edges) {
        if (e.from === focus) near.add(e.to);
        if (e.to === focus) near.add(e.from);
      }
      for (const b of bundles) {
        if (b.from === focus) near.add(b.to);
        if (b.to === focus) near.add(b.from);
      }
    }
    const inThread = new Set<string>();
    if (threadIds)
      for (const t of traffic)
        if (threadIds.has(t.id)) {
          inThread.add(t.from);
          inThread.add(t.to);
        }
    return { near, inThread };
  }, [focus, threadIds, forest, bundles, traffic]);

  const nodes = useMemo<StationNode[]>(
    () =>
      [...forest.pos].map(([id, p]) => {
        const s = bySession.get(id)!;
        const title = (s.name || id).slice(0, MAX_NAME);
        const sub = !s.live
          ? "absent"
          : [s.connected === false ? "link lost" : s.harness, s.activity]
              .filter(Boolean)
              .join(" · ") || "live";
        const dim = threadIds
          ? !live.inThread.has(id)
          : focus
            ? !live.near.has(id)
            : false;
        return {
          id,
          type: "station",
          position: p,
          width: NODE_W,
          height: NODE_H,
          draggable: false,
          selectable: false,
          focusable: false,
          connectable: false,
          data: {
            id,
            title,
            sub: String(sub),
            live: !!s.live,
            queued: Number(s.queued) || 0,
            selected: focus === id,
            dim,
            onPick: pickSession,
          },
        };
      }),
    [forest, bySession, focus, threadIds, live, pickSession],
  );

  const edges = useMemo<RouteEdge[] | Edge[]>(() => {
    const lineage: Edge[] = forest.edges.map((e) => ({
      id: `p:${e.from}>${e.to}`,
      source: e.from,
      target: e.to,
      sourceHandle: "out",
      targetHandle: "in",
      type: "smoothstep",
      className:
        "lineage" +
        (focus && focus !== e.from && focus !== e.to ? " is-dim" : ""),
      selectable: false,
      focusable: false,
    }));
    const routes: RouteEdge[] = bundles.map((b) => {
      const dim = threadIds
        ? !b.ids.some((i) => threadIds.has(i))
        : focus
          ? b.from !== focus && b.to !== focus
          : false;
      const name = (id: string) => bySession.get(id)?.name || id;
      return {
        id: `t:${b.key}`,
        source: b.from,
        target: b.to,
        sourceHandle: "cs",
        targetHandle: "ct",
        type: "route",
        selectable: false,
        focusable: false,
        zIndex: dim ? 1 : 5,
        markerEnd: {
          type: MarkerType.ArrowClosed,
          color: COLOR[b.kind],
          width: 14,
          height: 14,
        },
        data: {
          kind: b.kind,
          label: b.kind + (b.count > 1 ? ` ×${b.count}` : ""),
          latestId: b.latestId,
          dim,
          aria: `${b.kind} from ${name(b.from)} to ${name(b.to)}, ${b.count} message${b.count > 1 ? "s" : ""}. Open latest.`,
          fresh: fresh.has(b.key),
          onPick: pickTraffic,
        },
      };
    });
    return [...lineage, ...routes];
  }, [forest, bundles, bySession, focus, threadIds, fresh, pickTraffic]);

  // fit once when the first sessions arrive; afterwards the camera belongs to the user
  const fitted = useRef(false);
  const measured = useNodesInitialized();
  useEffect(() => {
    if (!measured || fitted.current || !nodes.length) return;
    fitted.current = true;
    void rf.fitView({ padding: 0.18, maxZoom: 1.1 });
  }, [measured, nodes.length, rf]);
  const nLive = sessions.filter((s) => s.live).length;
  return (
    <div className="mesh-map" role="group" aria-label="Mesh map">
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        nodesDraggable={false}
        nodesConnectable={false}
        elementsSelectable={false}
        nodesFocusable={false}
        edgesFocusable={false}
        panOnScroll={false}
        minZoom={0.15}
        maxZoom={1.6}
        fitView
        fitViewOptions={{ padding: 0.18, maxZoom: 1.1 }}
        onPaneClick={() => cb.current.onClear()}
      />
      {!nodes.length && (
        <div className="empty" role="status">
          <strong>No sessions on this mesh</strong>
          <span>
            Nothing has registered yet. Sessions appear here once an agent
            connects.
          </span>
        </div>
      )}
      <div className="tools" role="toolbar" aria-label="Map view">
        <button
          type="button"
          onClick={() => void rf.zoomOut({ duration: 150 })}
          aria-label="Zoom out"
        >
          −
        </button>
        <button
          type="button"
          onClick={() => void rf.zoomIn({ duration: 150 })}
          aria-label="Zoom in"
        >
          +
        </button>
        <button
          type="button"
          onClick={() =>
            void rf.fitView({ padding: 0.2, maxZoom: 1, duration: 250 })
          }
        >
          Fit
        </button>
      </div>
      <p className="status">
        {sessions.length} session{sessions.length === 1 ? "" : "s"} · {nLive}{" "}
        live · {bundles.length} route{bundles.length === 1 ? "" : "s"}
        {omitted > 0 && ` (+${omitted} older not drawn)`}
        {hidden > 0 &&
          ` · ${hidden} message${hidden === 1 ? "" : "s"} not drawable`}
      </p>
    </div>
  );
}

export default function MeshMap(props: Props) {
  return (
    <ReactFlowProvider>
      <Inner {...props} />
    </ReactFlowProvider>
  );
}
