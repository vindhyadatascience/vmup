import { useState } from "react";
import { Choice, FormPage, PathButtons, Select, Text, useSubmit } from "./form";
import type { Go } from "./pages";
import { App, type DataDirContents, type DataDirPlan, type Settings } from "./service";

export default function SettingsPage({ settings, go }: { settings: Settings; go: Go }) {
  const [plan, setPlan] = useState<DataDirPlan | null>(null);
  if (plan) return <ChangeDataDir plan={plan} onBack={() => setPlan(null)} onDone={() => go({ at: "vms" })} />;
  return (
    <>
      <ImageProject settings={settings} go={go} />
      <Terminal settings={settings} go={go} />
      <DataDir key={settings.dataDir} settings={settings} go={go} onPlan={setPlan} />
    </>
  );
}

function ImageProject({ settings, go }: { settings: Settings; go: Go }) {
  const [project, setProject] = useState(settings.imageProject);
  const { busy, error, submit } = useSubmit();
  return (
    <FormPage
      title="Images"
      submit="Save"
      busy={busy}
      busyText="Saving…"
      disabled={project.trim() === settings.imageProject}
      error={error}
      onBack={() => go({ at: "vms" })}
      onSubmit={() => submit(App.SetImageProject(project), () => setProject(project.trim()))}
    >
      <Text
        label="Image project (optional)"
        value={project}
        onChange={setProject}
        hint="A Google Cloud project whose images are offered first for a new VM. Leave it empty for the standard public images only."
      />
    </FormPage>
  );
}

function Terminal({ settings, go }: { settings: Settings; go: Go }) {
  const [terminal, setTerminal] = useState(settings.terminal);
  const { busy, error, submit } = useSubmit();
  const installed = settings.terminals ?? [];
  const known = !settings.terminal || installed.some((t) => t.id === settings.terminal);
  return (
    <FormPage
      title="Terminal"
      submit="Save"
      busy={busy}
      busyText="Saving…"
      disabled={terminal === settings.terminal}
      error={error}
      onBack={() => go({ at: "vms" })}
      onSubmit={() => submit(App.SetTerminal(terminal), () => {})}
    >
      <Select label="Open SSH sessions in" value={terminal} onChange={setTerminal} hint="For sessions outside the app. Only terminals that are installed are listed.">
        <option value="">Automatic{settings.automaticTerminal && ` (${settings.automaticTerminal})`}</option>
        {installed.map((t) => (
          <option key={t.id} value={t.id}>
            {t.name}
          </option>
        ))}
        {!known && <option value={settings.terminal}>{settings.terminal} (not installed)</option>}
      </Select>
    </FormPage>
  );
}

function DataDir({ settings, go, onPlan }: { settings: Settings; go: Go; onPlan: (plan: DataDirPlan) => void }) {
  const [dir, setDir] = useState(settings.dataDir);
  const { busy, error, submit } = useSubmit();
  return (
    <FormPage
      title="Data"
      submit="Change…"
      busy={busy}
      disabled={dir.trim() === settings.dataDir}
      error={error}
      onBack={() => go({ at: "vms" })}
      onSubmit={() => submit(App.PlanDataDir(dir), onPlan)}
    >
      <Text
        label="Data directory"
        value={dir}
        onChange={setDir}
        placeholder={settings.defaultDataDir}
        hint="Where vmup keeps the configuration and Terraform state of your VMs and disks. Every vmup program on this computer uses it."
      >
        <PathButtons files={false} onPick={setDir} />
      </Text>
    </FormPage>
  );
}

function Contents({ title, contents }: { title: string; contents: DataDirContents }) {
  const items = [...(contents.vms ?? []), ...(contents.disks ?? [])];
  return (
    <div className="field">
      <h3>{title}</h3>
      <p className="path">{contents.dir}</p>
      {items.length === 0 && <p className="hint">Nothing of vmup's is there.</p>}
      <ul className="items">
        {contents.vms?.map((v) => (
          <li key={v.name}>
            VM {v.name} <span className="hint">{v.detail}</span>
          </li>
        ))}
        {contents.disks?.map((d) => (
          <li key={d.name}>
            Disk {d.name} <span className="hint">{d.detail}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function ChangeDataDir({ plan, onBack, onDone }: { plan: DataDirPlan; onBack: () => void; onDone: () => void }) {
  const [how, setHow] = useState<"move" | "switch">(plan.cannotMove ? "switch" : "move");
  const { busy, error, submit } = useSubmit();
  return (
    <FormPage
      title="Change the Data Directory"
      submit={how === "move" ? "Move and Switch" : "Switch"}
      back="Back"
      busy={busy}
      busyText="Starting…"
      error={error}
      onBack={onBack}
      onSubmit={() => submit(App.SetDataDir(plan.to.dir, how === "move"), onDone)}
    >
      <div className="columns">
        <Contents title="From" contents={plan.from} />
        <Contents title="To" contents={plan.to} />
      </div>
      <Choice
        legend="What is there now"
        value={how}
        onChange={setHow}
        options={[
          {
            value: "move",
            label: "Move it along",
            hint: plan.cannotMove ? `Not possible: ${plan.cannotMove}` : "vmup keeps managing your VMs and disks",
            disabled: Boolean(plan.cannotMove),
          },
          { value: "switch", label: "Leave it behind", hint: "vmup no longer sees those VMs and disks, but they keep costing money" },
        ]}
      />
    </FormPage>
  );
}
