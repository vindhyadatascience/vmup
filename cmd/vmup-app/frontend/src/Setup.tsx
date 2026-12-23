import type { ReactNode } from "react";
import { AuthKind } from "../bindings/github.com/vindhyadatascience/vmup/internal/core";
import { App, type Run, type State } from "./service";

function LoginButton({ state, run, kind }: { state: State; run: Run; kind: AuthKind }) {
  const login = state.ops?.find((op) => op.login && op.status === "running");
  if (login?.login === kind) {
    return (
      <span className="actions">
        <span className="busy">Continue in your browser…</span>
        <button disabled={login.cancelling} onClick={() => run(App.Cancel(login.id))}>
          Cancel
        </button>
      </span>
    );
  }
  return (
    <button className="primary" disabled={login !== undefined} onClick={() => run(App.Login(kind))}>
      Log In
    </button>
  );
}

function Step({ done, title, text, children }: { done: boolean; title: string; text: string; children: ReactNode }) {
  return (
    <li className={done ? "done" : ""}>
      <span className="mark" aria-label={done ? "Done" : "To do"}>
        {done ? "✓" : ""}
      </span>
      <div>
        <h3>{title}</h3>
        {!done && <p>{text}</p>}
      </div>
      {!done && children}
    </li>
  );
}

/** What is left to set up before vmup can reach Google Cloud. */
export default function Setup({ state, run, onSkip }: { state: State; run: Run; onSkip: () => void }) {
  const pre = state.preflight!;
  return (
    <section className="setup">
      <h2>Connect to Google Cloud</h2>
      <p>vmup manages VMs in your own Google Cloud projects, through the gcloud CLI on this computer.</p>
      <ol>
        <Step
          done={pre.gcloudInstalled}
          title="Install the gcloud CLI"
          text="Follow Google's instructions, then check again."
        >
          <span className="actions">
            <button className="primary" onClick={() => run(App.OpenInstallPage())}>
              Open Instructions
            </button>
            <button disabled={state.refreshing} onClick={() => run(App.Refresh())}>
              Check Again
            </button>
          </span>
        </Step>
        <Step
          done={pre.loggedIn}
          title="Log in to Google Cloud"
          text="To list, start and stop VMs and to open tunnels to them."
        >
          {pre.gcloudInstalled && <LoginButton state={state} run={run} kind={AuthKind.AuthLogin} />}
        </Step>
        <Step
          done={pre.adc}
          title="Set up application credentials"
          text="A second login, which Terraform uses to create and change VMs."
        >
          {pre.gcloudInstalled && <LoginButton state={state} run={run} kind={AuthKind.AuthADC} />}
        </Step>
      </ol>
      {(state.vms?.length ?? 0) > 0 && (
        <button className="link" onClick={onSkip}>
          Show VMs anyway
        </button>
      )}
    </section>
  );
}

/** A reminder above the VMs of a login that is missing. */
export function LoginNotice({ state, run }: { state: State; run: Run }) {
  const pre = state.preflight!;
  if (!pre.gcloudInstalled) {
    return (
      <div className="notice">
        <span>The gcloud CLI is not installed, so VMs cannot be reached.</span>
        <button onClick={() => run(App.OpenInstallPage())}>Open Instructions</button>
      </div>
    );
  }
  if (!pre.loggedIn) {
    return (
      <div className="notice">
        <span>You are not logged in to Google Cloud, so VMs cannot be reached.</span>
        <LoginButton state={state} run={run} kind={AuthKind.AuthLogin} />
      </div>
    );
  }
  return (
    <div className="notice">
      <span>Creating or changing VMs needs application credentials as well. Starting and stopping them does not.</span>
      <LoginButton state={state} run={run} kind={AuthKind.AuthADC} />
    </div>
  );
}
