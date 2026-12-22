import { useState } from "react";
import { Check, Choice, Facts, FormPage, Options, Select, Text, useLoad, useSubmit } from "./form";
import type { Go } from "./pages";
import { App, type DataDisk, type DiskConfig, type DiskPlan, type State, type VM } from "./service";
import ZoneFields from "./ZoneFields";

const TYPES: Record<string, string> = {
  "pd-standard": "Standard, a hard disk (pd-standard)",
  "pd-balanced": "Balanced, a solid-state disk (pd-balanced)",
  "pd-ssd": "Fast, a solid-state disk (pd-ssd)",
};

/** Creates a data disk, or takes over one that exists. */
export function NewDisk({ existing, go }: { existing?: boolean; go: Go }) {
  const project = useLoad("project", () => App.CurrentProject());
  if (project.loading) return <p className="empty">Loading…</p>;
  return <NewDiskForm project={project.value ?? ""} existing={existing} go={go} />;
}

function NewDiskForm({ project, existing, go }: { project: string; existing?: boolean; go: Go }) {
  const [region, setRegion] = useState("us-central1");
  const [cfg, setCfg] = useState<DiskConfig>({ name: "", project, zone: "us-central1-a", type: "pd-balanced", sizeGB: "50" });
  const [plan, setPlan] = useState<DiskPlan | null>(null);
  const { busy, error, submit, clear } = useSubmit();
  const set = (change: Partial<DiskConfig>) => setCfg((old) => ({ ...old, ...change }));
  const done = () => go({ at: "disks" });

  if (plan) {
    return (
      <FormPage
        title={`Create disk ${plan.config.name}?`}
        submit="Create Disk"
        back="Back"
        busy={busy}
        busyText="Starting…"
        error={error}
        onBack={() => {
          clear();
          setPlan(null);
        }}
        onSubmit={() => submit(App.CreateDisk(plan), done)}
      >
        <Facts
          rows={[
            ["Project", plan.config.project],
            ["Zone", plan.config.zone],
            ["Type", TYPES[plan.config.type]],
            ["Size", `${plan.toGB} GB`],
          ]}
        />
        <Cost plan={plan} />
      </FormPage>
    );
  }
  return (
    <FormPage
      title={existing ? "Import a Disk" : "New Data Disk"}
      submit={existing ? "Import Disk" : "Review…"}
      busy={busy}
      error={error}
      onBack={done}
      onSubmit={() => (existing ? submit(App.ImportDisk(cfg), done) : submit(App.PlanDisk(cfg), setPlan))}
    >
      {existing && <p className="hint">vmup then manages a disk that is already in Google Cloud. The disk and its data stay as they are.</p>}
      <div className="columns">
        <Text
          label="Name"
          value={cfg.name}
          required
          autoFocus
          onChange={(name) => set({ name })}
          hint={existing ? "The disk's name in Google Cloud" : "Lowercase letters, digits and hyphens"}
        />
        <Text label="Project ID" value={cfg.project} required onChange={(p) => set({ project: p })} hint="The Google Cloud project it belongs to" />
      </div>
      <ZoneFields
        project={cfg.project}
        region={region}
        zone={cfg.zone}
        onChange={(r, zone) => {
          setRegion(r);
          set({ zone });
        }}
      />
      {!existing && (
        <>
          <p className="hint">A disk can only be attached to VMs in its own zone.</p>
          <div className="columns">
            <Select label="Type" value={cfg.type} onChange={(type) => set({ type })}>
              {Object.entries(TYPES).map(([type, label]) => (
                <option key={type} value={type}>
                  {label}
                </option>
              ))}
            </Select>
            <Text label="Size (GB)" value={cfg.sizeGB} required inputMode="numeric" onChange={(sizeGB) => set({ sizeGB })} hint="At least 10. It can grow later, but not shrink." />
          </div>
        </>
      )}
    </FormPage>
  );
}

function Cost({ plan }: { plan: DiskPlan }) {
  if (plan.monthlyUSD === 0) return null;
  return <p className="hint">It will cost roughly ${plan.monthlyUSD.toFixed(2)} a month, whether attached or not.</p>;
}

export function ResizeDisk({ disk, go }: { disk: DataDisk; go: Go }) {
  const [size, setSize] = useState(disk.sizeGB);
  const [plan, setPlan] = useState<DiskPlan | null>(null);
  const { busy, error, submit, clear } = useSubmit();
  const done = () => go({ at: "disks" });
  if (plan) {
    return (
      <FormPage
        title={`Grow disk ${disk.name}?`}
        submit="Grow Disk"
        back="Back"
        busy={busy}
        busyText="Starting…"
        error={error}
        onBack={() => {
          clear();
          setPlan(null);
        }}
        onSubmit={() => submit(App.ResizeDisk(plan), done)}
      >
        <Facts
          rows={[
            ["Size now", `${plan.fromGB} GB`],
            ["New size", `${plan.toGB} GB`],
          ]}
        />
        <p className="hint">It cannot be shrunk again. The filesystem on it is not enlarged; do that on the VM.</p>
        <Cost plan={plan} />
      </FormPage>
    );
  }
  return (
    <FormPage
      title={`Resize ${disk.name}`}
      submit="Review…"
      busy={busy}
      error={error}
      onBack={done}
      onSubmit={() => submit(App.PlanResize(disk.name, size), setPlan)}
    >
      <Text
        label="New size (GB)"
        value={size}
        required
        autoFocus
        inputMode="numeric"
        onChange={setSize}
        hint={`It has ${disk.sizeGB} GB now. Disks can grow but not shrink.`}
      />
    </FormPage>
  );
}

const together = (vm: VM, disk: DataDisk) => vm.project === disk.project && vm.zone === disk.zone;

/** Attaches a disk to a VM, starting from either. */
export function AttachDisk({ vm: fromVM, disk: fromDisk, state, go }: { vm?: string; disk?: string; state: State; go: Go }) {
  const vms = state.vms ?? [];
  const disks = state.disks ?? [];
  const back = () => go({ at: fromVM ? "vms" : "disks" });

  const vm0 = vms.find((v) => v.name === fromVM);
  const disk0 = disks.find((d) => d.name === fromDisk);
  // A disk in use can only be shared, and only if it already is.
  const free = (d: DataDisk) => (d.users ?? []).length === 0 || d.readOnly;
  const diskChoices = disk0 ? [disk0] : disks.filter((d) => vm0 && together(vm0, d) && free(d) && !d.users?.includes(vm0.name));
  const vmChoices = vm0 ? [vm0] : vms.filter((v) => disk0 && v.state === "running" && together(v, disk0) && !disk0.users?.includes(v.name));

  const [diskName, setDiskName] = useState(diskChoices[0]?.name ?? "");
  const [vmName, setVMName] = useState(vmChoices[0]?.name ?? "");
  const [mode, setMode] = useState<"rw" | "ro">("rw");
  const [mount, setMount] = useState(true);
  const [mountPoint, setMountPoint] = useState<string | null>(null); // null until edited
  const [format, setFormat] = useState(false);
  const [fsType, setFSType] = useState("ext4");
  const [owner, setOwner] = useState<string | null>(null);
  const { busy, error, submit } = useSubmit();

  const disk = diskChoices.find((d) => d.name === diskName) ?? diskChoices[0];
  const vm = vmChoices.find((v) => v.name === vmName) ?? vmChoices[0];
  if (!disk || !vm) {
    return (
      <section className="page">
        <h2>Attach a Disk</h2>
        {disk0 ? (
          <p>
            No other running VM is in the disk's project ({disk0.project}) and zone ({disk0.zone}). A disk can only be attached to
            a VM in the same place, and the VM has to run so that the disk can be mounted.
          </p>
        ) : (
          <p>There is no data disk free in this VM's project and zone{vm0 && ` (${vm0.project}, ${vm0.zone})`}. Create one there first.</p>
        )}
        <div className="actions">
          <span className="spacer" />
          <button onClick={back}>Back</button>
        </div>
      </section>
    );
  }

  const shared = (disk.users ?? []).length > 0;
  const readOnly = shared || mode === "ro";
  const canFormat = mount && !readOnly && !disk.formatted;
  return (
    <FormPage
      title={vm0 ? `Attach a Disk to ${vm.name}` : `Attach ${disk.name}`}
      submit={canFormat && format ? "Format and Attach…" : "Attach"}
      busy={busy}
      busyText="Starting…"
      error={error}
      onBack={back}
      onSubmit={() =>
        submit(
          App.AttachDisk({
            disk: disk.name,
            vm: vm.name,
            readOnly,
            mount,
            mountPoint: mountPoint ?? "",
            format: canFormat && format,
            fsType,
            owner: readOnly ? "" : (owner ?? vm.username),
          }),
          back,
        )
      }
    >
      {vm0 ? (
        <Select label="Disk" value={disk.name} onChange={setDiskName}>
          {diskChoices.map((d) => (
            <option key={d.name} value={d.name}>{`${d.name} (${d.sizeGB} GB, ${d.type})`}</option>
          ))}
        </Select>
      ) : (
        <Select label="VM" value={vm.name} onChange={setVMName} hint="Running VMs in the disk's project and zone">
          <Options values={vmChoices.map((v) => v.name)} />
        </Select>
      )}
      <Choice
        legend="Access"
        value={readOnly ? "ro" : "rw"}
        onChange={setMode}
        options={[
          { value: "rw", label: "Read and write", hint: shared ? "Not while other VMs use the disk" : "For one VM at a time", disabled: shared },
          { value: "ro", label: "Read only", hint: "Several VMs can use the disk at once" },
        ]}
      />
      <Check label="Mount it on the VM" hint="Now and whenever the VM starts. Otherwise it is only attached." checked={mount} onChange={setMount} />
      {mount && (
        <>
          <div className="columns">
            <Text label="Mount point" value={mountPoint ?? `/mnt/disks/${disk.name}`} required onChange={setMountPoint} hint="The folder on the VM where its files appear" />
            {!readOnly && <Text label="Owner" value={owner ?? vm.username} onChange={setOwner} hint="The user on the VM who can write to it" />}
          </div>
          {canFormat && (
            <>
              <Select label="Filesystem" value={fsType} onChange={setFSType} hint="A blank disk is formatted with it">
                <option value="ext4">ext4 (recommended)</option>
                <option value="xfs">xfs</option>
              </Select>
              <Check label="Format it even if it is not blank" hint="This erases all data on the disk." checked={format} onChange={setFormat} />
            </>
          )}
        </>
      )}
    </FormPage>
  );
}

/** Detaches a disk from its VMs, or a VM's disks. */
export function DetachDisk({ vm, disk, state, go }: { vm?: string; disk?: string; state: State; go: Go }) {
  const names = vm
    ? (state.vms?.find((v) => v.name === vm)?.disks ?? []).map((d) => d.name)
    : (state.disks?.find((d) => d.name === disk)?.users ?? []);
  const [picked, setPicked] = useState(names.length > 1 ? "" : (names[0] ?? ""));
  const { busy, error, submit } = useSubmit();
  const back = () => go({ at: vm ? "vms" : "disks" });
  const all = picked === "" && names.length > 1;
  return (
    <FormPage
      title={vm ? `Detach from ${vm}` : `Detach ${disk}`}
      submit="Detach"
      busy={busy}
      busyText="Starting…"
      disabled={names.length === 0}
      error={error}
      onBack={back}
      onSubmit={() => {
        if (vm) submit(App.DetachDisks(vm, all ? names : [picked]), back);
        else submit(App.DetachDisk(disk!, all ? "" : picked), back);
      }}
    >
      {names.length === 0 && <p>Nothing is attached.</p>}
      {names.length > 1 && (
        <Select label={vm ? "Disk" : "VM"} value={picked} onChange={setPicked}>
          <option value="">{`All ${names.length}`}</option>
          <Options values={names} />
        </Select>
      )}
      {names.length === 1 && <p>{vm ? `The disk ${names[0]} is detached from ${vm}.` : `The disk ${disk} is detached from ${names[0]}.`}</p>}
      <p className="hint">On a running VM the disk is unmounted first, so close what uses its files. The data on it is kept.</p>
    </FormPage>
  );
}
