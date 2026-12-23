// A question of a session's notes: a large open title and separate boxes under it. A click on the
// title or a box picks it, like a notebook's cell, and Claude can ask which one it is.

import type { MouseEvent, ReactNode } from "react";
import { pick, usePicked, type Cell } from "../lib/cell.ts";
import { Icon } from "./Icon.tsx";

const ownClick = "a, button, input, select, textarea, summary, iframe, [role=button]";

/** Not a click on something in it, a double click on a word, or the end of selecting text. */
export const isPlainClick = (e: MouseEvent) =>
  e.detail <= 1 && !(e.target as Element).closest(ownClick) && !!getSelection()?.isCollapsed;

function PickCell({ cell, line, className, children }: { cell: Cell | null; line?: number; className: string; children: ReactNode }) {
  const on = usePicked(cell);
  const toggle = () => pick(on ? null : cell);
  const click = (e: MouseEvent) => {
    if (isPlainClick(e)) toggle();
  };
  return (
    <div className={"cell " + className + (on ? " is-on" : "")} data-line={line}
      {...(cell && {
        role: "group", tabIndex: 0, "aria-current": on || undefined, onClick: click,
        "aria-label": `Question ${cell.question}` + (cell.box ? `, box ${cell.box}` : ""),
        onKeyDown: (e) => {
          if (e.target !== e.currentTarget || (e.key !== "Enter" && e.key !== " ")) return;
          e.preventDefault();
          toggle();
        },
      })}>
      {children}
    </div>
  );
}

export function Question({ n, id, cell, line, title, source, children }: {
  n: number; id: string; cell: Cell | null; line?: number; title: ReactNode; source: ReactNode; children: ReactNode;
}) {
  return (
    <section className="question">
      <PickCell cell={cell} line={line} className="question-head">
        <span className="question-n num">{n}</span>
        <h2 id={id}>{title}</h2>
        {source && <p className="question-src"><Icon name="slides" /><span>{source}</span></p>}
      </PickCell>
      {children}
    </section>
  );
}

export function Box({ cell, line, children }: { cell: Cell | null; line?: number; children: ReactNode }) {
  return <PickCell cell={cell} line={line} className="box"><div className="box-in">{children}</div></PickCell>;
}
