import { useState } from "react";
import { CopyButton, Facts, useLoad } from "./form";
import Menu from "./Menu";
import { openIn } from "./openIn";
import type { Go } from "./pages";
import { openTerminal } from "./Terminals";
import { App, type Run, type State } from "./service";

/** A VM's configuration, its password and how to reach it. */
export default function VMInfo({ name, state, run, go }: { name: string; state: State; run: Run; go: Go }) {
  const vm = state.vms?.find((v) => v.name === name);
  // Again when an operation has ended, which may have changed it.
  const info = useLoad(`${name}/${state.ops?.filter((op) => op.ended).length ?? 0}`, () => App.VMInfo(name));
  const [shown, setShown] = useState(false);
  const cfg = info.value?.config;
  const password = info.value?.password ?? "";
  return (
    <section className="page">
      <h2>{name}</h2>
      {info.error && <p className="problem">{info.error}</p>}
      {cfg && info.value && (
        <Facts
          rows={[
            ["Status", vm?.status],
            ["Project", cfg.project],
            ["Zone", cfg.zone],
            ["Machine type", cfg.machineType],
            ["Image", `${cfg.image} (${cfg.imageProject})`],
            ["Boot disk", `${cfg.bootDiskGB} GB`],
            ["Data disks", vm?.disks?.map((d) => `${d.name} (${d.sizeGB} GB${d.readOnly ? ", read-only" : ""})`).join(", ")],
            ["Ports", cfg.ports],
            ["Open tunnels", vm?.ports?.filter((p) => p.up).map((p) => p.url || `localhost:${p.local} → ${p.remote}`).join(", ")],
            ["Username", cfg.username],
            [
              "Password",
              password && (
                <span className="actions">
                  <code>{shown ? password : "••••••••••••"}</code>
                  <button onClick={() => setShown(!shown)}>{shown ? "Hide" : "Show"}</button>
                  <CopyButton text={password} />
                </span>
              ),
            ],
            [
              "SSH",
              <span className="actions">
                <code>{info.value.sshCommand}</code>
                <CopyButton text={info.value.sshCommand} />
              </span>,
            ],
          ]}
        />
      )}
      <p className="hint">The username and password are for services on the VM, such as RStudio.</p>
      <div className="actions">
        <span className="spacer" />
        <button onClick={() => go({ at: "vms" })}>Back</button>
        <button onClick={() => go({ at: "edit-vm", vm: name })}>Edit…</button>
        {vm?.state === "running" && (
          <>
            <Menu label="Open in Another Terminal" name={name} items={openIn(name, state.settings, run)} />
            <button className="primary" onClick={() => openTerminal(App.OpenVMTerminal(name), run, go)}>
              Terminal
            </button>
          </>
        )}
      </div>
    </section>
  );
}
