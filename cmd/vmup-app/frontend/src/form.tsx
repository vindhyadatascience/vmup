import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { InputHTMLAttributes, ReactNode, SelectHTMLAttributes } from "react";
import { Clipboard, Dialogs } from "@wailsio/runtime";
import { errorText } from "./service";

/** A form in the main area. Children are its fields. */
export function FormPage(props: {
  title: string;
  submit: string;
  onSubmit: () => void;
  onBack: () => void;
  back?: string;
  busy?: boolean;
  busyText?: string;
  disabled?: boolean;
  danger?: boolean;
  error?: string;
  children: ReactNode;
}) {
  // A new step starts at its top, however far the one before was scrolled.
  const form = useRef<HTMLFormElement>(null);
  // In braces: scrollTo may return a promise, which React would take for a cleanup function.
  useLayoutEffect(() => {
    form.current?.closest("main")?.scrollTo(0, 0);
  }, [props.title]);
  return (
    <form
      ref={form}
      className="page"
      onSubmit={(e) => {
        e.preventDefault();
        if (!props.busy && !props.disabled) props.onSubmit();
      }}
    >
      <h2>{props.title}</h2>
      {props.children}
      {props.error && (
        <p className="problem" role="alert">
          {props.error}
        </p>
      )}
      <div className="actions">
        {props.busy && <span className="busy">{props.busyText ?? "Checking…"}</span>}
        <span className="spacer" />
        <button type="button" onClick={props.onBack}>
          {props.back ?? "Cancel"}
        </button>
        <button className={props.danger ? "danger" : "primary"} disabled={props.busy || props.disabled}>
          {props.submit}
        </button>
      </div>
    </form>
  );
}

function Labelled({ label, hint, children }: { label: string; hint?: ReactNode; children: (id: string) => ReactNode }) {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children(id)}
      {hint && <p className="hint">{hint}</p>}
    </div>
  );
}

type TextProps = Omit<InputHTMLAttributes<HTMLInputElement>, "onChange" | "value" | "children"> & {
  label: string;
  hint?: ReactNode;
  value: string;
  onChange: (value: string) => void;
  children?: ReactNode; // buttons beside the input
};

export function Text({ label, hint, onChange, children, ...rest }: TextProps) {
  return (
    <Labelled label={label} hint={hint}>
      {(id) => (
        <div className="input">
          <input
            id={id}
            type="text"
            autoComplete="off"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            onChange={(e) => onChange(e.target.value)}
            {...rest}
          />
          {children}
        </div>
      )}
    </Labelled>
  );
}

type SelectProps = Omit<SelectHTMLAttributes<HTMLSelectElement>, "onChange"> & {
  label: string;
  hint?: ReactNode;
  onChange: (value: string) => void;
};

/** Children are the options. */
export function Select({ label, hint, onChange, ...rest }: SelectProps) {
  return (
    <Labelled label={label} hint={hint}>
      {(id) => <select id={id} onChange={(e) => onChange(e.target.value)} {...rest} />}
    </Labelled>
  );
}

export function Options({ values }: { values: string[] }) {
  return values.map((v) => (
    <option key={v} value={v}>
      {v}
    </option>
  ));
}

export function Check(props: { label: string; hint?: string; checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <label className="check">
      <input type="checkbox" checked={props.checked} onChange={(e) => props.onChange(e.target.checked)} />
      <span>
        {props.label}
        {props.hint && <span className="hint">{props.hint}</span>}
      </span>
    </label>
  );
}

export function Choice<T extends string>(props: {
  legend: string;
  value: T;
  options: { value: T; label: string; hint?: string; disabled?: boolean }[];
  onChange: (value: T) => void;
}) {
  const name = useId();
  return (
    <fieldset>
      <legend>{props.legend}</legend>
      {props.options.map((o) => (
        <label key={o.value} className="check">
          <input
            type="radio"
            name={name}
            checked={props.value === o.value}
            disabled={o.disabled}
            onChange={() => props.onChange(o.value)}
          />
          <span>
            {o.label}
            {o.hint && <span className="hint">{o.hint}</span>}
          </span>
        </label>
      ))}
    </fieldset>
  );
}

/** Name and value pairs; empty values are left out. */
export function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="facts">
      {rows
        .filter(([, value]) => value)
        .map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{value}</dd>
          </div>
        ))}
    </dl>
  );
}

// Only the test build runs in a browser, whose page comes from a web server. It
// has no native clipboard or dialogs.
const inBrowser = /^https?:$/.test(location.protocol) && !location.hostname.startsWith("wails");

const copy = (text: string) => (inBrowser ? navigator.clipboard.writeText(text) : Clipboard.SetText(text));

export function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(timer);
  }, [copied]);
  return (
    <button type="button" onClick={() => copy(text).then(() => setCopied(true), console.error)}>
      {copied ? "Copied" : "Copy"}
    </button>
  );
}

/** Buttons that let the user pick a path. One dialog cannot offer both files and folders on every system. */
export function PathButtons({ files, onPick }: { files: boolean; onPick: (path: string) => void }) {
  if (inBrowser) return null; // the path can still be typed
  const pick = (folder: boolean) =>
    void Dialogs.OpenFile({
      CanChooseFiles: !folder,
      CanChooseDirectories: folder,
      CanCreateDirectories: folder,
      ShowHiddenFiles: true,
      AllowsMultipleSelection: false,
    }).then((path) => path && onPick(path), console.error); // it is also rejected when the user cancels
  return (
    <>
      {files && (
        <button type="button" onClick={() => pick(false)}>
          Choose File…
        </button>
      )}
      <button type="button" onClick={() => pick(true)}>
        Choose Folder…
      </button>
    </>
  );
}

/** Runs one call at a time on behalf of a form and keeps why it failed. */
export function useSubmit() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => void (mounted.current = false);
  }, []);
  const submit = useCallback(<T,>(call: Promise<T>, then: (result: T) => void) => {
    setBusy(true);
    setError("");
    call
      .then(
        (result) => mounted.current && then(result), // unless the user has left the form
        (e: unknown) => setError(errorText(e)),
      )
      .finally(() => setBusy(false));
  }, []);
  return { busy, error, submit, clear: useCallback(() => setError(""), []) };
}

export interface Loaded<T> {
  /** undefined until loaded, or if that failed */
  value?: T;
  loading: boolean;
  error: string;
}

/**
 * Loads something the form needs, again whenever key changes. Nothing is loaded
 * while key is null.
 */
export function useLoad<T>(key: string | null, load: () => Promise<T>): Loaded<T> {
  const [got, setGot] = useState<{ key: string; value?: T; error: string }>();
  const latest = useRef(load);
  latest.current = load;
  useEffect(() => {
    if (key === null) return;
    let stale = false;
    latest.current().then(
      (value) => stale || setGot({ key, value, error: "" }),
      (e: unknown) => stale || setGot({ key, error: errorText(e) }),
    );
    return () => void (stale = true);
  }, [key]);
  if (key === null || got?.key !== key) return { loading: key !== null, error: "" };
  return { value: got.value, loading: false, error: got.error };
}

/** value, once it has stopped changing for a moment. */
export function useSettled(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), 500);
    return () => clearTimeout(timer);
  }, [value]);
  return settled;
}
