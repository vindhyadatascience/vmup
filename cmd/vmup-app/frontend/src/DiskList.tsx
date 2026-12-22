import { useState } from "react";
import { matches } from "./filter";
import Menu from "./Menu";
import type { Go } from "./pages";
import { App, runningDiskOp, type DataDisk, type Run, type State } from "./service";

export default function DiskList({ state, run, go }: { state: State; run: Run; go: Go }) {
  const [filter, setFilter] = useState("");
  const disks = state.disks ?? [];
  if (!state.loaded) return <p className="empty">Loading disks…</p>;
  if (disks.length === 0) {
    return (
      <div className="empty">
        <h2>No data disks yet</h2>
        <p>A data disk keeps your files when a VM is destroyed, and can move from one VM to the next.</p>
        <p className="choices">
          <button className="primary" onClick={() => go({ at: "new-disk" })}>
            New Disk…
          </button>
          <button onClick={() => go({ at: "import-disk" })}>Import Disk…</button>
        </p>
      </div>
    );
  }
  const shown = disks.filter((d) =>
    matches(filter, {
      name: d.name,
      project: d.project,
      zone: d.zone,
      type: d.type,
      status: d.status,
      vm: d.users?.join(" "),
    }),
  );
  return (
    <>
      <div className="toolbar">
        <input type="search" placeholder="Filter, such as zone:us-east1" aria-label="Filter disks" value={filter} onChange={(e) => setFilter(e.target.value)} />
        <span className="spacer" />
        <button onClick={() => go({ at: "import-disk" })}>Import Disk…</button>
        <button className="primary" onClick={() => go({ at: "new-disk" })}>
          New Disk…
        </button>
      </div>
      {shown.length === 0 && <p className="empty">No disk matches the filter.</p>}
      <ul className="vms">
        {shown.map((d) => (
          <Row key={d.name} disk={d} state={state} run={run} go={go} />
        ))}
      </ul>
    </>
  );
}

function Row({ disk, state, run, go }: { disk: DataDisk; state: State; run: Run; go: Go }) {
  const users = disk.users ?? [];
  const op = runningDiskOp(state, disk.name);
  return (
    <li>
      <div className="vm">
        <h3>
          {disk.name}
          <span className="status">{disk.status.toLowerCase()}</span>
        </h3>
        <p className="meta">{[`${disk.sizeGB} GB`, disk.type, disk.zone, disk.project].filter(Boolean).join(" · ")}</p>
        <p className="meta">{users.length > 0 ? `Attached to ${users.join(", ")}${disk.readOnly ? " (read-only)" : ""}` : "Not attached"}</p>
        {disk.statusError && <p className="problem">{disk.statusError}</p>}
      </div>
      {op ? (
        <div className="actions">
          <span className="busy">{op.cancelling ? "Cancelling…" : `${op.title}…`}</span>
          <button disabled={op.cancelling} onClick={() => run(App.Cancel(op.id))}>
            Cancel
          </button>
        </div>
      ) : (
        <div className="actions">
          {users.length > 0 && <button onClick={() => go({ at: "detach", disk: disk.name })}>Detach…</button>}
          {(users.length === 0 || disk.readOnly) && (
            <button className={users.length === 0 ? "primary" : ""} onClick={() => go({ at: "attach", disk: disk.name })}>
              Attach…
            </button>
          )}
          <Menu
            label="More"
            name={disk.name}
            items={[
              { label: "Resize…", onClick: () => go({ at: "resize-disk", disk: disk.name }) },
              users.length === 0 && { label: "Delete…", danger: true, onClick: () => run(App.DeleteDisk(disk.name)) },
            ]}
          />
        </div>
      )}
    </li>
  );
}
