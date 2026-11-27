import { createRoot } from "react-dom/client";
import { useMemo, useState } from "react";
import MeshMap from "./MeshMap";
import { kind, thread, type Snapshot } from "./model";
import { useStudio } from "./useStudio";
import "./style.css";

const empty: Snapshot = { sessions: [], traffic: [], traffic_supported: false };
const clock = (v: string | Date) =>
  new Date(v).toLocaleTimeString(undefined, {
    hour12: false,
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
function Brand() {
  return (
    <span className="brand">
      <svg viewBox="0 0 32 32" aria-hidden="true">
        <path
          d="M4 23V9l12 14V9l12 14V9"
          fill="none"
          stroke="currentColor"
          strokeWidth="3.4"
          strokeLinejoin="round"
        />
      </svg>
      Mesh Studio
    </span>
  );
}
function Arrow() {
  return (
    <svg className="arrow" aria-label="to" viewBox="0 0 18 12">
      <path
        d="M1 6h14m-4-4 4 4-4 4"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
      />
    </svg>
  );
}
function App() {
  const api = useStudio();
  const [focus, choose] = useState<string | null>(null),
    [message, select] = useState<string | null>(null);
  const [frozen, freeze] = useState<{ data: Snapshot; at: Date | null } | null>(
      null,
    ),
    [query, search] = useState("");
  const [limit, setLimit] = useState(30);
  const data = frozen?.data ?? api.snapshot ?? empty,
    { sessions, traffic } = data;
  const byId = useMemo(
    () => new Map(sessions.map((s) => [s.id, s])),
    [sessions],
  );
  const ids = useMemo(
    () => (message ? thread(traffic, message) : null),
    [message, traffic],
  );
  const selected = focus ? byId.get(focus) : undefined;
  const msg = message ? traffic.find((m) => m.id === message) : undefined;
  const rows = useMemo(
    () =>
      traffic
        .filter(
          (m) =>
            (!ids || ids.has(m.id)) &&
            (!focus || m.from === focus || m.to === focus),
        )
        .slice()
        .reverse(),
    [traffic, ids, focus],
  );
  const name = (id: string) => byId.get(id)?.name ?? id;
  const onSession = (id: string) => {
      choose(id);
      select(null);
      setLimit(30);
    },
    onTraffic = (id: string) => {
      select(id);
      choose(null);
      setLimit(30);
    },
    clear = () => {
      choose(null);
      select(null);
      setLimit(30);
    };
  const at = frozen?.at ?? api.updated;
  const state = api.error
    ? "Disconnected"
    : frozen
      ? "Frozen"
      : api.snapshot
        ? "Observing"
        : "Connecting";
  if (api.closed)
    return (
      <main className="exit-screen">
        <Brand />
        <h1>Studio closed.</h1>
        <p>Your agents and mesh were not stopped. You can close this tab.</p>
      </main>
    );
  return (
    <div className="shell">
      <header className="mast">
        <Brand />
        <span className="mast-rule" />
        <span className="mast-detail">Local workspace</span>
        <span
          className={"connection " + (state === "Observing" ? "online" : "")}
          role="status"
        >
          <i />
          {state}
        </span>
        <button className="exit" onClick={api.close}>
          Close Studio
        </button>
      </header>
      {api.error && (
        <div className="notice" role="status">
          {api.error} {at && "Showing last snapshot at " + clock(at) + "."}{" "}
          <button onClick={api.reconnect}>Reconnect</button>
        </div>
      )}
      <main className="workbench">
        <aside className="index" aria-label="Session index">
          <div className="sect">
            <h2>Sessions</h2>
            <span className="count">{sessions.length}</span>
          </div>
          <input
            type="search"
            value={query}
            placeholder="Find a session…"
            aria-label="Find a session"
            onChange={(e) => search(e.target.value)}
          />
          <div className="roster">
            {sessions
              .filter((s) =>
                (name(s.id) + " " + s.id + " " + (s.harness ?? ""))
                  .toLowerCase()
                  .includes(query.toLowerCase()),
              )
              .map((s) => (
                <button
                  className={"roster-row " + (focus === s.id ? "chosen" : "")}
                  key={s.id}
                  onClick={() => onSession(s.id)}
                  aria-pressed={focus === s.id}
                >
                  <i
                    className={s.connected ? "connected" : s.live ? "live" : ""}
                  />
                  <span>
                    <strong>{name(s.id)}</strong>
                    <small>{s.harness ?? "Unknown harness"}</small>
                  </span>
                </button>
              ))}
            {query &&
              !sessions.some((s) =>
                (name(s.id) + " " + s.id + " " + (s.harness ?? ""))
                  .toLowerCase()
                  .includes(query.toLowerCase()),
              ) && <p>No matches.</p>}
          </div>
          <section className="inspector">
            <h2>{message ? "Thread" : focus ? "Agent focus" : "Inspector"}</h2>
            {selected ? (
              <>
                <h3>{name(selected.id)}</h3>
                <p>{selected.task?.summary || "No current task published."}</p>
                <dl>
                  <dt>Harness</dt>
                  <dd>{selected.harness ?? "Unknown"}</dd>
                  <dt>Activity</dt>
                  <dd>{selected.activity ?? "Unknown"}</dd>
                  <dt>Queue</dt>
                  <dd>{selected.queued}</dd>
                  {selected.role && (
                    <>
                      <dt>Role</dt>
                      <dd>{selected.role.name}</dd>
                    </>
                  )}
                  {selected.parent && (
                    <>
                      <dt>Parent</dt>
                      <dd>{name(selected.parent)}</dd>
                    </>
                  )}
                </dl>
                <code>{selected.id}</code>
              </>
            ) : msg ? (
              <>
                <h3>
                  {name(msg.from)} <Arrow /> {name(msg.to)}
                </h3>
                <p>
                  {rows.length} retained{" "}
                  {rows.length === 1 ? "message" : "messages"} in this thread.
                </p>
                <dl>
                  <dt>Selected</dt>
                  <dd>{kind(msg)}</dd>
                  <dt>Accepted</dt>
                  <dd>{clock(msg.at)}</dd>
                  <dt>Seen</dt>
                  <dd>{msg.seen_at ? clock(msg.seen_at) : "Not confirmed"}</dd>
                </dl>
                <code>{msg.id}</code>
              </>
            ) : (
              <p>
                {focus || message
                  ? "Selection no longer in this snapshot."
                  : "Select a station or message to inspect its connections."}
              </p>
            )}
            {(message || focus) && (
              <button className="text-btn" onClick={clear}>
                Clear focus
              </button>
            )}
          </section>
        </aside>
        <div className="surface">
          <section className="map-panel" aria-label="Agent network">
            <div className="map-heading">
              <div>
                <h1>Mesh atlas</h1>
                <p>
                  {focus
                    ? "Agent focus"
                    : message
                      ? "Thread focus"
                      : "Session topology"}{" "}
                  <span>/</span> {sessions.length} stations
                </p>
              </div>
              <button
                disabled={!api.snapshot}
                onClick={() =>
                  freeze(frozen ? null : { data, at: api.updated })
                }
              >
                {frozen ? "Resume view" : "Freeze view"}
              </button>
            </div>
            <div className="map">
              {api.snapshot ? (
                <MeshMap
                  sessions={sessions}
                  traffic={traffic}
                  focus={focus}
                  threadIds={ids}
                  onSession={onSession}
                  onTraffic={onTraffic}
                  onClear={clear}
                  paused={!!frozen || !!api.error}
                />
              ) : (
                <div className="empty">
                  <strong>
                    {api.error ? "Mesh unavailable" : "Connecting to the mesh"}
                  </strong>
                  <span>No session or message data loaded.</span>
                </div>
              )}
            </div>
            <div className="map-foot">
              <span className="legend">
                <i />
                Spawn <i />
                Ask <i />
                Reply <i />
                Send
              </span>
              <span>
                {frozen ? "Frozen at" : api.error ? "Last snapshot" : "Updated"}{" "}
                {at ? clock(at) : "—"}
              </span>
            </div>
          </section>
          <section className="ledger">
            <div className="ledger-title">
              <div>
                <h2>Signal log</h2>
                <p>
                  {focus
                    ? "Messages involving " + name(focus)
                    : message
                      ? "Retained messages in the selected thread"
                      : "Recent messages accepted by this mesh"}
                </p>
              </div>
              <span className="count">{rows.length}</span>
            </div>
            {rows.length > 0 ? (
              <>
                <div className="events">
                  {rows.slice(0, limit).map((m) => (
                    <button
                      key={m.id}
                      className={
                        "event " + (message === m.id ? "selected" : "")
                      }
                      onClick={() => onTraffic(m.id)}
                      aria-label={
                        kind(m) +
                        " from " +
                        name(m.from) +
                        " to " +
                        name(m.to) +
                        " at " +
                        clock(m.at)
                      }
                    >
                      <time>{clock(m.at)}</time>
                      <span className={"tag " + kind(m)}>{kind(m)}</span>
                      <span className="ledger-route">
                        {name(m.from)} <Arrow /> {name(m.to)}
                      </span>
                      <code>#{m.id.slice(0, 8)}</code>
                    </button>
                  ))}
                </div>
                {rows.length > limit && (
                  <button className="more" onClick={() => setLimit(limit + 30)}>
                    Show older messages
                  </button>
                )}
              </>
            ) : (
              <p className="blank">
                {!api.snapshot
                  ? "Waiting for a mesh snapshot."
                  : !data.traffic_supported
                    ? "Traffic metadata is unavailable on this daemon. Session topology is still available."
                    : focus || message
                      ? "No retained messages for this selection."
                      : "No retained messages yet. New traffic will appear here."}
              </p>
            )}
          </section>
        </div>
      </main>
    </div>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
