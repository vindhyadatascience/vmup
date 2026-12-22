/** What the main area shows. */
export type Page =
  | { at: "vms" | "disks" | "settings" | "new-vm" | "new-disk" | "import-disk" }
  | { at: "terminals"; id?: number }
  | { at: "edit-vm" | "vm-info" | "copy"; vm: string }
  | { at: "resize-disk"; disk: string }
  | { at: "attach" | "detach"; vm: string }
  | { at: "attach" | "detach"; disk: string };

export type Go = (page: Page) => void;
