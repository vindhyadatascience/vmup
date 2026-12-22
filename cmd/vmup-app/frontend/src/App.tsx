import { useState } from "react";
import Activity from "./Activity";
import CopyFiles from "./CopyFiles";
import Dialog from "./Dialog";
import { AttachDisk, DetachDisk, NewDisk, ResizeDisk } from "./DiskForms";
import DiskList from "./DiskList";
import type { Go, Page } from "./pages";
import SettingsPage from "./SettingsPage";
import Setup, { LoginNotice } from "./Setup";
import Terminals from "./Terminals";
import VMForm from "./VMForm";
import VMInfo from "./VMInfo";
import VMList from "./VMList";
import { App as Service, useCalls, useService, type Run, type State } from "./service";

const TABS = [
  { at: "vms", label: "VMs" },
  { at: "disks", label: "Data Disks" },
  { at: "terminals", label: "Terminals" },
  { at: "settings", label: "Settings" },
] as const;

export default function App() {
  const { state, logs } = useService();
  const { run, error, clear } = useCalls();
  const [skipSetup, setSkipSetup] = useState(false);
  const [page, setPage] = useState<Page>({ at: "vms" });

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
        <nav>
          {TABS.map((tab) => (
            <button key={tab.at} aria-current={page.at === tab.at ? "page" : undefined} onClick={() => setPage({ at: tab.at })}>
              {tab.label}
            </button>
          ))}
        </nav>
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

      <main className={page.at === "terminals" ? "filled" : undefined}>
        {needsSetup && !skipSetup && page.at !== "settings" && page.at !== "terminals" ? (
          <Setup state={state} run={run} onSkip={() => setSkipSetup(true)} />
        ) : (
          <>
            {pre && !pre.ready && <LoginNotice state={state} run={run} />}
            <Current key={JSON.stringify(page)} page={page} state={state} run={run} go={setPage} />
          </>
        )}
      </main>

      <Activity state={state} logs={logs} run={run} />
      {state.question && <Dialog key={state.question.id} question={state.question} />}
      <footer>vmup {state.version}</footer>
    </div>
  );
}

function Current({ page, state, run, go }: { page: Page; state: State; run: Run; go: Go }) {
  switch (page.at) {
    case "vms":
      return <VMList state={state} run={run} go={go} />;
    case "disks":
      return <DiskList state={state} run={run} go={go} />;
    case "terminals":
      return <Terminals id={page.id} state={state} run={run} go={go} />;
    case "settings":
      return <SettingsPage settings={state.settings} go={go} />;
    case "new-vm":
      return <VMForm go={go} />;
    case "edit-vm":
      return <VMForm vm={page.vm} go={go} />;
    case "vm-info":
      return <VMInfo name={page.vm} state={state} run={run} go={go} />;
    case "copy": {
      const vm = state.vms?.find((v) => v.name === page.vm);
      return vm ? <CopyFiles vm={vm} state={state} run={run} go={go} /> : <Gone name={page.vm} />;
    }
    case "new-disk":
      return <NewDisk go={go} />;
    case "import-disk":
      return <NewDisk existing go={go} />;
    case "resize-disk": {
      const disk = state.disks?.find((d) => d.name === page.disk);
      return disk ? <ResizeDisk disk={disk} go={go} /> : <Gone name={page.disk} />;
    }
    case "attach":
      return <AttachDisk {...page} state={state} go={go} />;
    case "detach":
      return <DetachDisk {...page} state={state} go={go} />;
  }
}

function Gone({ name }: { name: string }) {
  return <p className="empty">{name} is gone.</p>;
}
