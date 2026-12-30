import { useState } from "react";
import { FormPage, Facts, Select, Text, useLoad, useSettled, useSubmit } from "./form";
import type { Go } from "./pages";
import { App, type Image, type MachineType, type VMConfig, type VMPlan } from "./service";
import ZoneFields from "./ZoneFields";

/** Creates a VM, or edits the one named. */
export default function VMForm({ vm, go }: { vm?: string; go: Go }) {
  const start = useLoad(vm ?? "", () => (vm ? App.EditVMConfig(vm) : App.NewVMConfig()));
  if (!start.value) {
    return start.loading ? <p className="empty">Loading…</p> : <p className="problem">{start.error}</p>;
  }
  return <Form initial={start.value} create={!vm} go={go} />;
}

const key = (img: Image) => `${img.project}/${img.name}`;

function Form({ initial, create, go }: { initial: VMConfig; create: boolean; go: Go }) {
  const [cfg, setCfg] = useState(initial);
  const [plan, setPlan] = useState<VMPlan | null>(null);
  const { busy, error, submit, clear } = useSubmit();
  const set = (change: Partial<VMConfig>) => setCfg((old) => ({ ...old, ...change }));

  // The image, from the lists or typed if there are none.
  const images = useLoad(create ? "images" : null, () => App.Images());
  const own = images.value?.own ?? [];
  const standard = images.value?.standard ?? [];
  const all = [...own, ...standard];
  const image = all.find((i) => i.name === cfg.image && i.project === cfg.imageProject) ?? all[0];
  const savedArch = useLoad(create ? null : "arch", () => App.ImageArch(cfg.imageProject, cfg.image));
  const arch = create ? image?.arch : savedArch.value;

  // The machine types follow the zone, and fit the image's architecture.
  const zone = useSettled(cfg.zone);
  const project = useSettled(cfg.project);
  const machines = useLoad(project && zone ? `${project}/${zone}` : null, () => App.MachineTypes(project, zone));
  const known = machines.value?.types ?? [];
  const types = known.filter((t) => !arch || t.arch === arch);
  const chosen = known.find((t) => t.name === cfg.machineType);
  const fits = types.some((t) => t.name === cfg.machineType);
  // A VM keeps a type that is not listed, unless it is sure not to work.
  const keep = !create && !chosen;
  const machineType = fits || keep || machines.loading ? cfg.machineType : create ? (types[0]?.name ?? "") : "";

  const effective: VMConfig = {
    ...cfg,
    ...(image && { image: image.name, imageProject: image.project }),
    machineType,
  };
  const settling = zone !== cfg.zone || project !== cfg.project;

  if (plan) {
    return (
      <Review
        plan={plan}
        machine={known.find((t) => t.name === plan.config.machineType)}
        busy={busy}
        error={error}
        onBack={() => {
          clear();
          setPlan(null);
        }}
        onApply={() => submit(App.ApplyVM(plan), () => go({ at: "vms" }))}
      />
    );
  }

  return (
    <FormPage
      title={create ? "New VM" : `Edit ${cfg.name}`}
      submit="Review…"
      busy={busy}
      disabled={settling || machines.loading || images.loading || savedArch.loading}
      error={error}
      onBack={() => go({ at: "vms" })}
      onSubmit={() => submit(App.PlanVM(effective, create), setPlan)}
    >
      {create ? (
        <>
          <div className="columns">
            <Text
              label="Name"
              value={cfg.name}
              required
              autoFocus
              onChange={(name) => set({ name })}
              hint="Lowercase letters, digits and hyphens"
            />
            <Text label="Project ID" value={cfg.project} required onChange={(p) => set({ project: p })} hint="The Google Cloud project to create it in" />
          </div>
          {images.value?.notice && <p className="hint warn">{images.value.notice}</p>}
          {images.loading || all.length > 0 ? (
            <Select
              label="Image"
              value={image ? key(image) : ""}
              disabled={images.loading}
              onChange={(k) => {
                const img = all.find((i) => key(i) === k);
                if (img) set({ image: img.name, imageProject: img.project });
              }}
            >
              {images.loading && <option value="">Loading images…</option>}
              <ImageGroups images={own} star />
              <ImageGroups images={standard} />
            </Select>
          ) : (
            <div className="columns">
              <Text label="Image project" value={cfg.imageProject} required onChange={(p) => set({ imageProject: p })} hint="The project that has the image" />
              <Text label="Image" value={cfg.image} required onChange={(i) => set({ image: i })} />
            </div>
          )}
          <ZoneFields project={cfg.project} region={cfg.region} zone={cfg.zone} onChange={(region, z) => set({ region, zone: z })} />
        </>
      ) : (
        <>
          <Facts
            rows={[
              ["Project", cfg.project],
              ["Image", `${cfg.image} (${cfg.imageProject})`],
              ["Zone", cfg.zone],
            ]}
          />
          <p className="hint">These are fixed: changing them would destroy the VM and create a new one.</p>
        </>
      )}
      <Select
        label="Machine type"
        value={machineType}
        required
        disabled={machines.loading}
        onChange={(t) => set({ machineType: t })}
        hint={machines.value?.notice || (arch && known.length > types.length ? `Only those that can run the image (${arch})` : undefined)}
      >
        {machines.loading && <option value={machineType}>Loading machine types…</option>}
        {!machines.loading && machineType === "" && <option value="">Choose a machine type</option>}
        {!machines.loading && keep && <option value={machineType}>{machineType} (current)</option>}
        <MachineGroup label="Recommended" types={types.filter((t) => t.common)} />
        <MachineGroup label="All others" types={types.filter((t) => !t.common)} />
      </Select>
      <div className="columns">
        <Text
          label="Boot disk (GB)"
          value={cfg.bootDiskGB}
          required
          inputMode="numeric"
          onChange={(bootDiskGB) => set({ bootDiskGB })}
          hint={create ? "For the system; deleted along with the VM" : "Grows in place; a smaller size would destroy and recreate the VM"}
        />
        <Text label="Ports" value={cfg.ports} onChange={(ports) => set({ ports })} hint="Tunnels as local:remote, such as 8787:8787,8888:80" />
      </div>
      <div className="columns">
        <Text label="Username" value={cfg.username} required onChange={(username) => set({ username })} hint="The part of your Google account before the @" />
        <Text label="Email domain" value={cfg.userDomain} onChange={(userDomain) => set({ userDomain })} hint="The part after the @; this account is given access" />
      </div>
    </FormPage>
  );
}

function ImageGroups({ images, star }: { images: Image[]; star?: boolean }) {
  const projects = [...new Set(images.map((i) => i.project))];
  return projects.map((p) => (
    <optgroup key={p} label={star ? `★ ${p}` : p}>
      {images
        .filter((i) => i.project === p)
        .map((i) => (
          <option key={key(i)} value={key(i)}>
            {i.family ? `${i.name} (${i.family})` : i.name}
          </option>
        ))}
    </optgroup>
  ));
}

function describe(t: MachineType): string {
  const price = t.hourlyUSD > 0 ? `, about ${usd(t.hourlyUSD)} an hour` : "";
  return `${t.cpus} vCPU, ${Number(t.memoryGB.toFixed(1))} GB${price}`;
}

function MachineGroup({ label, types }: { label: string; types: MachineType[] }) {
  if (types.length === 0) return null;
  return (
    <optgroup label={label}>
      {types.map((t) => (
        <option key={t.name} value={t.name}>
          {`${t.name} (${describe(t)})`}
        </option>
      ))}
    </optgroup>
  );
}

export function usd(n: number): string {
  return `$${n < 0.1 ? n.toFixed(3) : n.toFixed(2)}`;
}

function Review(props: {
  plan: VMPlan;
  machine?: MachineType;
  busy: boolean;
  error: string;
  onBack: () => void;
  onApply: () => void;
}) {
  const { plan, machine } = props;
  const cfg = plan.config;
  const changes = plan.changes ?? [];
  return (
    <FormPage
      title={plan.create ? `Create ${cfg.name}?` : `Update ${cfg.name}?`}
      submit={plan.create ? "Create VM" : plan.replaces ? "Update and Maybe Recreate" : "Update VM"}
      danger={plan.replaces}
      back="Back"
      busy={props.busy}
      busyText="Starting…"
      error={props.error}
      onBack={props.onBack}
      onSubmit={props.onApply}
    >
      {plan.replaces && (
        <p className="callout">
          This may destroy the VM and create it anew, with the loss of everything on its boot disk. Copy what you need off it
          first. Data disks are kept.
        </p>
      )}
      {plan.create ? (
        <Facts
          rows={[
            ["Project", cfg.project],
            ["Zone", cfg.zone],
            ["Image", `${cfg.image} (${cfg.imageProject})`],
            ["Machine type", machine ? `${cfg.machineType}, ${machine.cpus} vCPU, ${Number(machine.memoryGB.toFixed(1))} GB` : cfg.machineType],
            ["Boot disk", `${cfg.bootDiskGB} GB`],
            ["Ports", cfg.ports || "none"],
            ["Access for", cfg.userDomain ? `${cfg.username}@${cfg.userDomain}` : cfg.username],
          ]}
        />
      ) : changes.length > 0 ? (
        <table className="changes">
          <tbody>
            {changes.map((ch) => (
              <tr key={ch.field}>
                <th scope="row">{ch.field}</th>
                <td>{ch.from || "none"}</td>
                <td>→</td>
                <td>{ch.to || "none"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <p>Nothing in the configuration changes. Updating it anyway repairs what is missing or was changed elsewhere.</p>
      )}
      {!plan.create && <p className="hint">The VM may restart, and its tunnels close meanwhile.</p>}
      <p className="hint">
        {plan.hourlyUSD > 0
          ? `The machine costs about ${usd(plan.hourlyUSD)} an hour while it runs. Disks and network traffic come on top.`
          : "There is no price estimate for this machine type."}
      </p>
    </FormPage>
  );
}
