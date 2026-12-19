// Ticking a task in read mode edits only its line. Everything else stays byte for byte.

const taskLine = /^(\s*(?:>\s*)*(?:[-*+]|\d+[.)])\s+\[)(.)(\].*)$/;
const doneDate = /[ \t]*✅\uFE0F?[ \t]*\d{4}-\d{2}-\d{2}/u;

/** Today in the reader's own time zone, as the Tasks plugin writes it. */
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
    rest = rest.slice(0, rest.length - trailing.length) + " ✅ " + date + trailing;
  }
  parts[line] = m[1] + (done ? "x" : " ") + rest + ending;
  return parts.join("");
}
