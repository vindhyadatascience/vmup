import { useEffect, useRef } from "react";
import { App, type Question } from "./service";

/** Puts a question from the service to the user. Escape means no. */
export default function Dialog({ question }: { question: Question }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);

  const answer = (yes: boolean) => void App.Answer(question.id, yes).catch(console.error);
  return (
    <dialog
      ref={ref}
      aria-labelledby="question"
      onCancel={(e) => {
        e.preventDefault(); // the service takes the question away
        answer(false);
      }}
    >
      <h2 id="question">{question.title}</h2>
      {question.text && <p>{question.text}</p>}
      <div className="actions">
        <button autoFocus onClick={() => answer(false)}>
          Cancel
        </button>
        <button className="danger" onClick={() => answer(true)}>
          {question.confirm}
        </button>
      </div>
    </dialog>
  );
}
