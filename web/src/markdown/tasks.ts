// Ticking a task in read mode edits only its line. Everything else stays byte for byte.

import type { Token } from "markdown-it";
import { parse } from "./parse.ts";
import { meta, type CallMeta } from "./syntax.ts";

// A list item may start inside another, as in "- - [ ] A1", like the server's taskRE.
const taskLine = /^(\s*(?:>\s*)*(?:(?:[-*+]|\d+[.)])\s+(?:>\s*)*)*?(?:[-*+]|\d+[.)])\s+\[)(.)(\](?:\s.*)?)$/;
const doneDate = /[ \t]*\{done\}`[^`\n]*`/g;

/** Today in the reader's own time zone, as YYYY-MM-DD. */
export function today(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

/** The source with the task on line (from 0) set to done or not, or null if that is not a task line. */
export function setTask(src: string, line: number, done: boolean, date: string): string | null {
  // Lines end where markdown-it ends them, at \n, \r\n or a lone \r. Each keeps its own ending.
  const parts = src.split(/(?<=\n|\r(?!\n))/);
  if (line < 0 || line >= parts.length) return null;
  const raw = parts[line];
  const ending = /(?:\r\n|\r|\n)$/.exec(raw)?.[0] ?? "";
  const m = taskLine.exec(raw.slice(0, raw.length - ending.length));
  if (!m) return null;
  let rest = m[3].replace(doneDate, "");
  if (done) {
    const trailing = /\s*$/.exec(rest)?.[0] ?? "";
    const dated = rest.slice(0, rest.length - trailing.length) + " {done}`" + date + "`" + trailing;
    // Text such as an open backtick would swallow the date. Then the task is ticked without one.
    if (readsDone(m[1] + "x" + dated, date)) rest = dated;
  }
  parts[line] = m[1] + (done ? "x" : " ") + rest + ending;
  return parts.join("");
}

function readsDone(line: string, date: string): boolean {
  const flat = (ts: Token[]): Token[] => ts.flatMap((t) => [t, ...(t.children ? flat(t.children) : [])]);
  return flat(parse(line).tokens).some((t) => {
    if (t.type !== "call") return false;
    const c = meta<CallMeta>(t).call;
    return c.name === "done" && c.body === date && !c.err;
  });
}
