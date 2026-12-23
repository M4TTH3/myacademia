// An answer in steps, left to right: what they share stays on top, a strip of buttons picks the
// step, and its text is below. Every text takes the same room, so nothing jumps.

import { createContext, useId, useState, type KeyboardEvent, type ReactNode } from "react";
import { usePrintingSteps } from "../lib/print.ts";

/** The step, from 0, that a shared diagram is drawn at. */
export const StepContext = createContext<{ step: number } | null>(null);

export interface Step {
  title: ReactNode;
  line?: number;
  body: ReactNode;
}

export function Steps({ line, shared, steps }: { line?: number; shared: ReactNode; steps: Step[] }) {
  const id = useId();
  const [picked, setPicked] = useState(0);
  const step = Math.min(picked, steps.length - 1); // an edit may take steps away
  const printing = usePrintingSteps();

  if (printing) {
    return (
      <div className="steps">
        {steps.map((s, i) => (
          <div key={i} className="step-print">
            <StepContext value={{ step: i }}>{shared}</StepContext>
            <StepContext value={null}><p className="step-title">{i + 1}. {s.title}</p>{s.body}</StepContext>
          </div>
        ))}
      </div>
    );
  }

  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    const n = steps.length;
    const to = { ArrowRight: (step + 1) % n, ArrowLeft: (step - 1 + n) % n, Home: 0, End: n - 1 }[e.key];
    if (to === undefined || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    e.preventDefault();
    setPicked(to);
    (e.currentTarget.children[to] as HTMLElement).focus();
  };
  return (
    <div className="steps" data-line={line}>
      <StepContext value={{ step }}>{shared}</StepContext>
      <div className="steps-strip" role="tablist" aria-label="Steps" onKeyDown={key}>
        {steps.map((s, i) => (
          <button key={i} type="button" role="tab" id={`${id}t${i}`} aria-controls={`${id}p${i}`} aria-selected={i === step}
            tabIndex={i === step ? 0 : -1} onClick={() => setPicked(i)}>
            {s.title}
          </button>
        ))}
      </div>
      <div className="steps-text">
        <StepContext value={null}>
          {steps.map((s, i) => (
            <div key={i} className={i === step ? "step" : "step is-off"} role="tabpanel" id={`${id}p${i}`} aria-labelledby={`${id}t${i}`}>
              <div data-line={s.line}>{s.body}</div>
            </div>
          ))}
        </StepContext>
      </div>
    </div>
  );
}
