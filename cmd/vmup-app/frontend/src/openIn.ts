import type { MenuItem } from "./Menu";
import { App, type Run, type Settings } from "./service";

/** Menu items that open a shell on a VM in each installed terminal, the preferred one first. */
export function openIn(vm: string, settings: Settings, run: Run): MenuItem[] {
  return (settings.terminals ?? []).map((t) => ({ label: t.name, onClick: () => run(App.OpenSSH(vm, t.id)) }));
}
