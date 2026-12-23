import { useEffect, useRef, useState } from "react";
import Menu from "./Menu";
import type { Go } from "./pages";
import { App, errorText, type Run, type State, type Terminal } from "./service";
import { connect } from "./terminal/connect";
import { createRenderer, isMac, type Renderer } from "./terminal/renderer";

/** Opens a terminal and goes there. */
export function openTerminal(open: Promise<number>, run: Run, go: Go) {
  run(open.then((id) => go({ at: "terminals", id })));
}

/** The terminals in the app, one of them shown. */
export default function Terminals({ id, state, run, go }: { id?: number; state: State; run: Run; go: Go }) {
  const all = state.terminals ?? [];
  const wanted = all.find((t) => t.id === id);
  // A new one is not in the state yet, one that was closed is not any more.
  const found = useRef(false);
  if (wanted) found.current = true;
  const shown = wanted ?? (id && !found.current ? undefined : all[all.length - 1]);
  const vms = state.vms?.filter((vm) => vm.state === "running") ?? [];

  const items = [
    { label: "This Computer", onClick: () => openTerminal(App.OpenShell(), run, go) },
    ...vms.map((vm) => ({ label: vm.name, onClick: () => openTerminal(App.OpenVMTerminal(vm.name), run, go) })),
  ];
  return (
    <section className="terminals">
      <div className="tabs">
        <ul aria-label="Terminals">
          {all.map((t) => (
            <li key={t.id} className={t === shown ? "tab shown" : "tab"}>
              <button aria-current={t === shown ? "true" : undefined} onClick={() => go({ at: "terminals", id: t.id })}>
                <span className={`dot ${t.running ? "running" : ""}`} />
                {t.title}
                {!t.running && <span className="status">ended</span>}
              </button>
              <button className="close" aria-label={`Close ${t.title}`} title="Close" onClick={() => run(App.CloseTerminal(t.id))}>
                ✕
              </button>
            </li>
          ))}
        </ul>
        <Menu label="New" name="terminal" items={items} />
      </div>
      {shown && <View key={shown.id} terminal={shown} run={run} go={go} />}
      {all.length === 0 && !id && (
        <div className="empty">
          <h2>No terminals open</h2>
          <p>Open a shell on a running VM, or on this computer.</p>
          <p className="choices">
            {items.slice(0, 4).map((item) => (
              <button key={item.label} onClick={item.onClick}>
                {item.label}
              </button>
            ))}
          </p>
        </div>
      )}
    </section>
  );
}

function View({ terminal, run, go }: { terminal: Terminal; run: Run; go: Go }) {
  const { id, vm } = terminal;
  const box = useRef<HTMLDivElement>(null);
  const screen = useRef<Renderer | null>(null);
  const [finding, setFinding] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let closed = false;
    let close = () => {};
    const failed = (e: unknown) => setError(errorText(e));
    createRenderer({ onLink: (url) => run(App.OpenLink(url)), onFind: () => setFinding(true) }).then((renderer) => {
      if (closed) return;
      screen.current = renderer;
      renderer.open(box.current!);
      const connection = connect(id, renderer, failed);
      const sizes = new ResizeObserver(connection.fit);
      sizes.observe(box.current!);
      renderer.focus();
      close = () => {
        sizes.disconnect();
        connection.close();
        renderer.dispose();
        screen.current = null;
      };
    }, failed);
    return () => {
      closed = true;
      close();
    };
  }, [id, run]);

  return (
    <>
      {error && <p className="problem">{error}</p>}
      <div className="screen">
        <div ref={box} />
        {finding && (
          <Find
            onFind={(text, back) => screen.current?.find(text, back) ?? false}
            onClose={() => {
              setFinding(false);
              screen.current?.focus();
            }}
          />
        )}
      </div>
      {!terminal.running && (
        <div className="ended" role="status">
          <span>
            {vm ? "The connection has ended" : "The shell has ended"}
            {terminal.exitCode !== 0 && ` with exit code ${terminal.exitCode}`}.
          </span>
          <button className="primary" onClick={() => openTerminal(App.ReopenTerminal(id), run, go)}>
            {vm ? "Reconnect" : "Open Again"}
          </button>
          <button onClick={() => run(App.CloseTerminal(id))}>Close</button>
        </div>
      )}
    </>
  );
}

function Find({ onFind, onClose }: { onFind: (text: string, back?: boolean) => boolean; onClose: () => void }) {
  const [text, setText] = useState("");
  const [found, setFound] = useState(true);
  const input = useRef<HTMLInputElement>(null);
  const find = (back: boolean) => setFound(!text || onFind(text, back));
  return (
    <form
      className="find"
      onSubmit={(e) => {
        e.preventDefault();
        find(true);
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") onClose();
        if (e.key === "Enter" && e.shiftKey) {
          e.preventDefault();
          find(false);
        }
        if (e.code === "KeyF" && (isMac ? e.metaKey : e.ctrlKey)) {
          e.preventDefault();
          input.current?.select();
        }
      }}
    >
      <input
        ref={input}
        type="search"
        autoFocus
        aria-label="Find in the terminal"
        placeholder="Find"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setFound(!e.target.value || onFind(e.target.value, true));
        }}
      />
      <span className="hint" role="status">
        {found ? "" : "Not found"}
      </span>
      <button title="Enter">Previous</button>
      <button type="button" title="Shift+Enter" onClick={() => find(false)}>
        Next
      </button>
      <button type="button" onClick={onClose}>
        Done
      </button>
    </form>
  );
}
