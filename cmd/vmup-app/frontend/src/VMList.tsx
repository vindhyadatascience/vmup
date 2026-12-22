import { useState } from "react";
import { matches } from "./filter";
import Menu from "./Menu";
import { openIn } from "./openIn";
import type { Go } from "./pages";
import { openTerminal } from "./Terminals";
import { App, runningOp, type Port, type Run, type State, type VM } from "./service";

export default function VMList({ state, run, go }: { state: State; run: Run; go: Go }) {
  const [filter, setFilter] = useState("");
  const vms = state.vms ?? [];
  if (!state.loaded) return <p className="empty">Loading VMs…</p>;
  if (vms.length === 0) {
    return (
      <div className="empty">
        <h2>No VMs yet</h2>
        <p>Create one in your Google Cloud project, with its ports tunnelled to this computer.</p>
        <p className="choices">
          <button className="primary" onClick={() => go({ at: "new-vm" })}>
            New VM…
          </button>
        </p>
      </div>
    );
  }
  const shown = vms.filter((vm) =>
    matches(filter, {
      name: vm.name,
      project: vm.project,
      zone: vm.zone,
      machine: vm.machineType,
      status: statusText(vm),
      disk: vm.disks?.map((d) => d.name).join(" "),
    }),
  );
  return (
    <>
      <div className="toolbar">
        <input
          type="search"
          placeholder="Filter, such as status:running"
          aria-label="Filter VMs"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <span className="spacer" />
        <button className="primary" onClick={() => go({ at: "new-vm" })}>
          New VM…
        </button>
      </div>
      {shown.length === 0 && <p className="empty">No VM matches the filter.</p>}
      <ul className="vms">
        {shown.map((vm) => (
          <Row key={vm.name} vm={vm} state={state} run={run} go={go} />
        ))}
      </ul>
    </>
  );
}

function statusText(vm: VM): string {
  const s = vm.status.toLowerCase().replaceAll("_", " ");
  return s === "terminated" ? "stopped" : s;
}

function Row({ vm, state, run, go }: { vm: VM; state: State; run: Run; go: Go }) {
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
      <Actions vm={vm} state={state} run={run} go={go} />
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

function Actions({ vm, state, run, go }: { vm: VM; state: State; run: Run; go: Go }) {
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
      {vm.state === "running" && <button onClick={() => openTerminal(App.OpenVMTerminal(vm.name), run, go)}>Terminal</button>}
      {vm.state === "running" && <button onClick={() => run(App.StopVM(vm.name))}>Stop…</button>}
      <Menu
        label="More"
        name={vm.name}
        items={[
          { label: "Details", onClick: () => go({ at: "vm-info", vm: vm.name }) },
          vm.state === "running" && { label: "Open in Another Terminal", items: openIn(vm.name, state.settings, run) },
          vm.state === "running" && {
            label: "Open Shell through Tunnel",
            onClick: () => run(App.OpenTunnelShell(vm.name, "")),
          },
          vm.state === "running" && { label: "Copy Files…", onClick: () => go({ at: "copy", vm: vm.name }) },
          { label: "Edit…", onClick: () => go({ at: "edit-vm", vm: vm.name }) },
          vm.state === "running" && { label: "Attach Disk…", onClick: () => go({ at: "attach", vm: vm.name }) },
          (vm.disks ?? []).length > 0 && { label: "Detach Disk…", onClick: () => go({ at: "detach", vm: vm.name }) },
          { label: "Destroy…", danger: true, onClick: () => run(App.DestroyVM(vm.name)) },
        ]}
      />
    </div>
  );
}
