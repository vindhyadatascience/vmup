import { useEffect, useRef, useState } from "react";
import { Text } from "./form";
import { App, type Question } from "./service";

/** Puts a question from the service to the user. Escape means no. */
export default function Dialog({ question }: { question: Question }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);

  const [typed, setTyped] = useState("");
  const confirmed = !question.typeName || typed.trim() === question.typeName;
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
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (confirmed) answer(true);
        }}
      >
        {question.typeName && <Text label={`Type ${question.typeName} to confirm`} value={typed} onChange={setTyped} autoFocus />}
        <div className="actions">
          <button type="button" autoFocus={!question.typeName} onClick={() => answer(false)}>
            Cancel
          </button>
          <button className="danger" disabled={!confirmed}>
            {question.confirm}
          </button>
        </div>
      </form>
    </dialog>
  );
}
