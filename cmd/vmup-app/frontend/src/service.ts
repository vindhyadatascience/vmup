import { useCallback, useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import * as App from "../bindings/github.com/vindhyadatascience/vmup/internal/desktop/app";
import type { Line, Op, State } from "../bindings/github.com/vindhyadatascience/vmup/internal/desktop";

export { App };
export type * from "../bindings/github.com/vindhyadatascience/vmup/internal/desktop";

/** The logs of the operations, by operation ID and line index. */
export type Logs = Record<number, Line[]>;

function addLines(logs: Logs, lines: Line[]): Logs {
  const next = { ...logs };
  const copied = new Set<number>();
  for (const line of lines) {
    if (!copied.has(line.op)) {
      next[line.op] = [...(next[line.op] ?? [])];
      copied.add(line.op);
    }
    next[line.op][line.index] = line;
  }
  return next;
}

/** Follows the service: its state (null at first) and the operations' logs. */
export function useService(): { state: State | null; logs: Logs } {
  const [state, setState] = useState<State | null>(null);
  const [logs, setLogs] = useState<Logs>({});

  useEffect(() => {
    // Listen before asking, so that nothing falls in between.
    const newer = (st: State) => setState((old) => (old && old.seq > st.seq ? old : st));
    const offState = Events.On("state", (e) => newer(e.data));
    const offLines = Events.On("lines", (e) => setLogs((old) => addLines(old, e.data ?? [])));
    App.State().then(newer, console.error);
    // What arrived by event is at least as new as this.
    App.Lines().then(
      (lines) => setLogs((old) => addLines(addLines({}, lines ?? []), Object.values(old).flat())),
      console.error,
    );
    return () => {
      offState();
      offLines();
    };
  }, []);

  return { state, logs };
}

export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/** Runs calls that may be refused, and keeps the reason the last one was. */
export function useCalls() {
  const [error, setError] = useState("");
  const run = useCallback((call: Promise<unknown>) => {
    setError("");
    call.catch((e: unknown) => setError(errorText(e)));
  }, []);
  return { run, error, clear: useCallback(() => setError(""), []) };
}

export type Run = ReturnType<typeof useCalls>["run"];

/** The operation that keeps others from the VM. Copying files does not. */
export function runningOp(state: State, vm: string): Op | undefined {
  return state.ops?.find((op) => op.status === "running" && op.vm === vm && !op.copies);
}

export function runningDiskOp(state: State, disk: string): Op | undefined {
  return state.ops?.find((op) => op.status === "running" && op.disk === disk);
}
