import { useState } from "react";
import Activity from "./Activity";
import Dialog from "./Dialog";
import Setup, { LoginNotice } from "./Setup";
import VMList from "./VMList";
import { App as Service, useCalls, useService } from "./service";

export default function App() {
  const { state, logs } = useService();
  const { run, error, clear } = useCalls();
  const [skipSetup, setSkipSetup] = useState(false);

  if (!state) return null;
  const pre = state.preflight;
  const needsSetup = pre != null && (!pre.gcloudInstalled || !pre.loggedIn);
  const vms = state.vms ?? [];
  const running = vms.filter((vm) => vm.state === "running").length;
  const tunnels = vms.flatMap((vm) => vm.ports ?? []).filter((p) => p.up).length;

  return (
    <div className="app">
      <header>
        <img src="/logo.svg" alt="" />
        <h1>vmup</h1>
        {state.loaded && vms.length > 0 && (
          <span className="summary">
            {running} running, {tunnels} {tunnels === 1 ? "tunnel" : "tunnels"} open
          </span>
        )}
        <span className="spacer" />
        <button onClick={() => run(Service.Refresh())} disabled={state.refreshing}>
          {state.refreshing ? "Refreshing…" : "Refresh"}
        </button>
        <button onClick={() => run(Service.StopAll())} disabled={running + tunnels === 0}>
          Stop All…
        </button>
      </header>

      {error && (
        <div className="notice error" role="alert">
          <span>{error}</span>
          <button onClick={clear}>Dismiss</button>
        </div>
      )}

      <main>
        {needsSetup && !skipSetup ? (
          <Setup state={state} run={run} onSkip={() => setSkipSetup(true)} />
        ) : (
          <>
            {pre && !pre.ready && <LoginNotice state={state} run={run} />}
            <VMList state={state} run={run} />
          </>
        )}
      </main>

      <Activity state={state} logs={logs} run={run} />
      {state.question && <Dialog key={state.question.id} question={state.question} />}
      <footer>vmup {state.version}</footer>
    </div>
  );
}
