import { useEffect, useRef, useState } from "react";
import { App, type Line, type Logs, type Op, type Run, type State } from "./service";

/** The running and recent operations with their logs. */
export default function Activity({ state, logs, run }: { state: State; logs: Logs; run: Run }) {
  const ops = state.ops ?? [];
  const [open, setOpen] = useState(true);
  // The operation whose log is shown: the newest unless the user picks one.
  const [picked, setPicked] = useState<number | null>(null);
  const newest = ops[0]?.id;
  useEffect(() => setPicked(null), [newest]);

  if (ops.length === 0) return null;
  const shown = ops.find((op) => op.id === picked) ?? ops[0];
  return (
    <section className={open ? "activity open" : "activity"}>
      <button className="heading" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="chevron">{open ? "▾" : "▸"}</span> Activity
        {!open && <span className={`latest ${ops[0].status}`}>{summary(ops[0])}</span>}
      </button>
      {open && (
        <div className="panes">
          <ul>
            {ops.map((op) => (
              <li key={op.id}>
                <button className={op === shown ? "op shown" : "op"} aria-current={op === shown} onClick={() => setPicked(op.id)}>
                  <span className={`mark ${op.status}`} aria-label={op.status}>
                    {MARKS[op.status]}
                  </span>
                  {op.title}
                  {op.progress && ` (${op.progress.percent}%)`}
                  <time>{new Date(op.started).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</time>
                </button>
              </li>
            ))}
          </ul>
          <Log key={shown.id} op={shown} lines={logs[shown.id] ?? []} run={run} />
        </div>
      )}
    </section>
  );
}

const MARKS: Record<string, string> = { running: "", done: "✓", partial: "!", failed: "✕", cancelled: "–" };

function summary(op: Op): string {
  switch (op.status) {
    case "running":
      return op.progress ? `${op.title}: ${op.progress.percent}%` : `${op.title}…`;
    case "done":
      return `${op.title}: done`;
    case "cancelled":
      return `${op.title}: cancelled`;
    default:
      return `${op.title}: ${op.message}`;
  }
}

function Log({ op, lines, run }: { op: Op; lines: Line[]; run: Run }) {
  const box = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  // Follow the end of the log unless the user has scrolled up.
  useEffect(() => {
    if (box.current && atEnd.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines, op.status]);

  return (
    <div className="log">
      {op.progress && (
        <div className="progress">
          <span className="file">{op.progress.file}</span>
          <progress max={100} value={op.progress.percent} aria-label={`${op.progress.file}: ${op.progress.percent}%`} />
          <span>
            {op.progress.percent}%, {op.progress.detail}
          </span>
        </div>
      )}
      <div className="body">
        <div
          className="lines"
          ref={box}
          onScroll={({ currentTarget: el }) => {
            atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8;
          }}
        >
          {lines.map((line) => line && <div key={line.index} className={line.level}>{line.text}</div>)}
          {op.message && <div className={op.status === "failed" ? "failure" : "warning"}>{op.message}</div>}
          {op.status === "cancelled" && <div className="output">Cancelled.</div>}
        </div>
        {op.status === "running" && (
          <button disabled={op.cancelling} onClick={() => run(App.Cancel(op.id))}>
            {op.cancelling ? "Cancelling…" : "Cancel"}
          </button>
        )}
        {op.status === "failed" && op.needsLogin && (
          <button className="primary" onClick={() => run(App.Login(op.needsLogin!))}>
            Log In
          </button>
        )}
        {op.canRetry && <button onClick={() => run(App.Retry(op.id))}>Try Again</button>}
      </div>
    </div>
  );
}
