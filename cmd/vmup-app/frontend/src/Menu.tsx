import { Fragment, useEffect, useRef, useState } from "react";

export interface MenuItem {
  label: string;
  onClick: () => void;
  danger?: boolean;
}

/** An item that shows or hides more items below it. */
export interface Submenu {
  label: string;
  items: MenuItem[];
}

/** A button that opens a menu. Items that are false are left out. */
export default function Menu({ label, name, items }: { label: string; name: string; items: (MenuItem | Submenu | false)[] }) {
  const [open, setOpen] = useState(false);
  const [expanded, setExpanded] = useState("");
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    setExpanded("");
    const list = box.current!.querySelector<HTMLElement>("[role=menu]")!;
    list.scrollIntoView({ block: "nearest" });
    list.querySelector("button")?.focus();
    const outside = (e: PointerEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);

  const itemButton = (item: MenuItem) => (
    <button
      key={item.label}
      role="menuitem"
      className={item.danger ? "destructive" : ""}
      onClick={() => {
        setOpen(false);
        item.onClick();
      }}
    >
      {item.label}
    </button>
  );
  const submenu = ({ label, items }: Submenu) => {
    const shown = expanded === label;
    return (
      <Fragment key={label}>
        <button
          role="menuitem"
          aria-haspopup="menu"
          aria-expanded={shown}
          onClick={() => setExpanded(shown ? "" : label)}
          onKeyDown={(e) => {
            if (e.key === "ArrowRight") setExpanded(label);
            if (e.key === "ArrowLeft") setExpanded("");
          }}
        >
          {label} {shown ? "▾" : "▸"}
        </button>
        {shown && (
          <div role="group" aria-label={label}>
            {items.map(itemButton)}
          </div>
        )}
      </Fragment>
    );
  };

  return (
    <div
      className="menu"
      ref={box}
      onKeyDown={(e) => {
        if (!open) return;
        if (e.key === "Escape" || e.key === "Tab") {
          setOpen(false);
          button.current?.focus();
        }
        const step = e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0;
        if (step) {
          e.preventDefault();
          const all = [...box.current!.querySelectorAll<HTMLElement>("[role=menuitem]")];
          const at = all.indexOf(document.activeElement as HTMLElement);
          all[(at + step + all.length) % all.length]?.focus();
        }
      }}
    >
      <button ref={button} aria-haspopup="menu" aria-expanded={open} aria-label={`${label}: ${name}`} onClick={() => setOpen(!open)}>
        {label} ▾
      </button>
      {open && (
        <div role="menu">
          {items.map((item) => item && ("items" in item ? submenu(item) : itemButton(item)))}
        </div>
      )}
    </div>
  );
}
