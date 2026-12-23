// A drawing Claude made, in the app's colours. It is built from the parts the reader let through
// (markdown/diagram.ts), and moves from step to step when steps share it.

import { createElement, useContext, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { readDiagram, type Part, type Range } from "../markdown/diagram.ts";
import { StepContext } from "./Steps.tsx";

const colours = ["blue", "teal", "amber", "red", "purple"];
const MOVE_MS = 350;

const at = (r: Range, step: number) => r.from <= step && (r.to === 0 || step <= r.to);

/** The step to draw, from 0. While it changes it is in between: from, to and how far. */
function useMove(step: number): [number, number, number] {
  const [move, setMove] = useState<[number, number, number]>([step, step, 1]);
  const last = useRef(step);
  useEffect(() => {
    const from = last.current;
    last.current = step;
    if (from === step || matchMedia("(prefers-reduced-motion: reduce)").matches) return setMove([step, step, 1]);
    let frame = 0;
    let start = 0;
    const next = (now: number) => {
      start ||= now;
      const t = Math.min((now - start) / MOVE_MS, 1);
      setMove([from, step, t * t * (3 - 2 * t)]);
      if (t < 1) frame = requestAnimationFrame(next);
    };
    frame = requestAnimationFrame(next);
    return () => cancelAnimationFrame(frame);
  }, [step]);
  return move;
}

const camel = (attr: string) => attr.replace(/-[a-z]/g, (m) => m[1].toUpperCase());

export function Diagram({ body, label, line }: { body: string; label: string; line?: number }) {
  const { svg } = useMemo(() => readDiagram(body), [body]);
  const steps = useContext(StepContext);
  const step = steps?.step ?? 0;
  const [from, to, t] = useMove(step);
  const id = "arrow" + useId().replace(/\W/g, "");
  if (!svg) return null;

  const heads = new Set<string>(); // the colours an arrow has
  const draw = (p: Part, key: number, colour: string): ReactNode => {
    const hot = !!p.hot && !!steps && at(p.hot, step + 1);
    const own = hot ? "hot" : p.classes.find((c) => colours.includes(c)) ?? colour;
    const props: Record<string, unknown> = { key };
    for (const [k, v] of p.attrs) props[camel(k)] = v;
    // An edit may leave a step without a value for a moment.
    for (const [k, v] of p.moving) props[camel(k)] = (v[from] ?? v[0]) + ((v[to] ?? v[0]) - (v[from] ?? v[0])) * t;
    const names = [...p.classes, hot && "hot", p.shown && steps && !at(p.shown, step + 1) && "is-off"].filter(Boolean);
    if (names.length) props.className = names.join(" ");
    if (p.classes.includes("arrow") || p.classes.includes("both")) {
      heads.add(own);
      props.markerEnd = `url(#${id}-${own})`;
      if (p.classes.includes("both")) props.markerStart = props.markerEnd;
    }
    return createElement(p.name, props, ...p.children.map((c, i) => (typeof c === "string" ? c : draw(c, i, own))));
  };
  const parts = svg.children.map((c, i) => (typeof c === "string" ? null : draw(c, i, "plain")));
  const viewBox = svg.attrs.find(([k]) => k === "viewBox")![1];
  const width = Number(viewBox.split(" ")[2]);
  return (
    <div className="diagram" data-line={line}>
      <svg viewBox={viewBox} role="img" aria-label={label} style={{ maxWidth: width, minWidth: Math.min(width, 640) * 0.66 }}>
        <defs>
          {[...heads].map((c) => (
            <marker key={c} id={`${id}-${c}`} className={c} viewBox="0 0 10 10" refX="8" refY="5"
              markerWidth="9" markerHeight="9" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
              <path d="M0 0.5L10 5L0 9.5z" />
            </marker>
          ))}
        </defs>
        {parts}
      </svg>
    </div>
  );
}
