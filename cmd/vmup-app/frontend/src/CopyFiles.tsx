import { useState } from "react";
import { Check, Choice, CopyButton, FormPage, PathButtons, Text, useLoad, useSubmit } from "./form";
import type { Go } from "./pages";
import { App, runningOp, type Run, type State, type VM } from "./service";

const DOWNLOADS = "~/Downloads";

/** Copies files to or from a VM. */
export default function CopyFiles({ vm, state, run, go }: { vm: VM; state: State; run: Run; go: Go }) {
  const [download, setDownload] = useState(false);
  const [local, setLocal] = useState("");
  const [remote, setRemote] = useState("~/");
  const [recurse, setRecurse] = useState(false);
  const [compress, setCompress] = useState(false);
  const { busy, error, submit } = useSubmit();
  const back = () => go({ at: "vms" });

  const here = (
    <Text
      key="local"
      label={download ? "To, on this computer" : "From this computer"}
      value={local}
      required
      onChange={setLocal}
      hint={download ? "A folder, or a new name for the file" : "A file or a folder"}
    >
      <PathButtons files={!download} onPick={setLocal} />
    </Text>
  );
  const there = (
    <Text
      key="remote"
      label={download ? `From ${vm.name}` : `To, on ${vm.name}`}
      value={remote}
      required
      onChange={setRemote}
      hint="~ is your home folder on the VM"
    />
  );
  return (
    <>
      <FormPage
        title={`Copy Files: ${vm.name}`}
        submit={download ? "Download" : "Upload"}
        busy={busy}
        busyText="Starting…"
        error={error}
        onBack={back}
        onSubmit={() => submit(App.CopyFiles({ vm: vm.name, download, local, remote, recurse: download && recurse, compress }), back)}
      >
        <Choice
          legend="Direction"
          value={download ? "down" : "up"}
          onChange={(d) => {
            setDownload(d === "down");
            // Paths typed for one direction are of no use for the other.
            setLocal(d === "down" ? DOWNLOADS : "");
          }}
          options={[
            { value: "up", label: `Upload to ${vm.name}` },
            { value: "down", label: "Download to this computer" },
          ]}
        />
        {download ? [there, here] : [here, there]}
        {download && <Check label="It is a folder" hint="Copy it with everything in it" checked={recurse} onChange={setRecurse} />}
        <Check label="Compress on the way" hint="Helps on slow connections" checked={compress} onChange={setCompress} />
        <p className="hint">Files of the same name at the destination are overwritten.</p>
      </FormPage>
      <OwnTools vm={vm} state={state} run={run} />
    </>
  );
}

/** A tunnel to the VM's SSH port, with commands that use it. */
function OwnTools({ vm, state, run }: { vm: VM; state: State; run: Run }) {
  const port = vm.ports?.find((p) => p.up && p.remote === "22")?.local;
  const commands = useLoad(port ?? null, () => App.TransferCommands(vm.name));
  const op = runningOp(state, vm.name);
  return (
    <section className="page">
      <h3>Use your own tools</h3>
      <p className="hint">A tunnel to the VM's SSH port lets scp, rsync and sftp on this computer reach it.</p>
      {commands.value?.map((c) => (
        <div key={c} className="command">
          <code>{c}</code>
          <CopyButton text={c} />
        </div>
      ))}
      <div className="actions">
        {op && <span className="busy">{op.title}…</span>}
        <span className="spacer" />
        {port ? (
          <button onClick={() => run(App.CloseTransferTunnel(vm.name))}>Close Tunnel</button>
        ) : (
          <button disabled={op !== undefined} onClick={() => run(App.OpenTransferTunnel(vm.name))}>
            Open Tunnel
          </button>
        )}
      </div>
    </section>
  );
}
