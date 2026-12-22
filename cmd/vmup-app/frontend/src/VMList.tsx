import { App, runningOp, type Port, type Run, type State, type VM } from "./service";

export default function VMList({ state, run }: { state: State; run: Run }) {
  const vms = state.vms ?? [];
  if (!state.loaded) return <p className="empty">Loading VMs…</p>;
  if (vms.length === 0) {
    return (
      <div className="empty">
        <h2>No VMs yet</h2>
        <p>
          Create one with <code>vmup</code> or <code>vmup vm create</code> in a terminal and it will show up here.
        </p>
      </div>
    );
  }
  return (
    <ul className="vms">
      {vms.map((vm) => (
        <Row key={vm.name} vm={vm} state={state} run={run} />
      ))}
    </ul>
  );
}

function statusText(vm: VM): string {
  const s = vm.status.toLowerCase().replaceAll("_", " ");
  return s === "terminated" ? "stopped" : s;
}

function Row({ vm, state, run }: { vm: VM; state: State; run: Run }) {
  const ports = vm.ports ?? [];
  const disks = vm.disks ?? [];
  return (
    <li>
      <div className="vm">
        <h3>
          <span className={`dot ${vm.state}`} />
          {vm.name}
          <span className="status">{statusText(vm)}</span>
        </h3>
        <p className="meta">{[vm.machineType, vm.zone, vm.project].filter(Boolean).join(" · ")}</p>
        {disks.length > 0 && (
          <p className="meta">
            {disks.map((d) => `${d.name} (${d.sizeGB} GB${d.readOnly ? ", read-only" : ""})`).join(" · ")}
          </p>
        )}
        {vm.statusError && <p className="problem">{vm.statusError}</p>}
        {ports.length > 0 && (
          <div className="ports">
            {ports.map((p) => (
              <PortLink key={`${p.local}:${p.remote}`} vm={vm} port={p} run={run} />
            ))}
          </div>
        )}
      </div>
      <Actions vm={vm} state={state} run={run} />
    </li>
  );
}

function PortLink({ vm, port, run }: { vm: VM; port: Port; run: Run }) {
  const text = port.local === port.remote ? port.local : `${port.local} → ${port.remote}`;
  if (port.url) {
    return (
      <button className="port up" title={`Open ${port.url} in the browser`} onClick={() => run(App.OpenTunnel(vm.name, port.local))}>
        localhost:{text} ↗
      </button>
    );
  }
  return (
    <span className={port.up ? "port up" : "port"} title={port.up ? "Tunnel for copying files" : "Tunnel is closed"}>
      {text}
    </span>
  );
}

function Actions({ vm, state, run }: { vm: VM; state: State; run: Run }) {
  const op = runningOp(state, vm.name);
  if (op) {
    return (
      <div className="actions">
        <span className="busy">{op.cancelling ? "Cancelling…" : `${op.title}…`}</span>
        <button disabled={op.cancelling} onClick={() => run(App.Cancel(op.id))}>
          Cancel
        </button>
      </div>
    );
  }
  const ports = vm.ports ?? [];
  const up = ports.some((p) => p.up);
  const down = ports.some((p) => !p.up);
  return (
    <div className="actions">
      {up && <button onClick={() => run(App.StopTunnels(vm.name))}>Close Tunnels</button>}
      {vm.state === "running" && down && (
        <button className="primary" onClick={() => run(App.StartTunnels(vm.name))}>
          Open Tunnels
        </button>
      )}
      {(vm.state === "stopped" || vm.state === "unknown") && (
        <button className="primary" onClick={() => run(App.StartVM(vm.name))}>
          Start
        </button>
      )}
      {vm.state === "running" && <button onClick={() => run(App.StopVM(vm.name))}>Stop…</button>}
    </div>
  );
}
