// The plugins notes call, and the checks on each call. They follow internal/syntax/plugins.go,
// word for word in their messages, so the editor and the MCP tools say the same thing.

export type Form = "inline" | "fence" | "container";

export interface Call {
  form: Form;
  name: string;
  command: string;
  attrs: [string, string][];
  arg: string;  // a block's text after the braces
  body: string; // inline and fence bodies
  err: string;  // why the call is refused, "" if it is fine
}

interface Plugin {
  forms: Partial<Record<Form, string[]>>; // the commands each form takes, "" for none, "*" for any
  attrs?: Record<string, (v: string) => boolean>;
  arg?: boolean;
  usage: string;
  body?: (c: Call) => string;
}

const isSize = (v: string) => /^[1-9][0-9]{0,3}$/.test(v);

function datePlugin(name: string): Plugin {
  return {
    forms: { inline: [""] },
    usage: `{${name}}\`2026-10-26\``,
    body: (c) => (validDate(c.body) ? "" : `"${c.body}" is not a date. Write YYYY-MM-DD, such as {${name}}\`2026-10-26\``),
  };
}

const plugins: Record<string, Plugin> = {
  math: {
    forms: { inline: ["", "display"], fence: [""] },
    usage: "{math}`x^2` inline, {math:display}`x^2` for a display, or a ```{math} block",
    body: (c) => (c.body.trim() === "" ? "the math is empty" : ""),
  },
  link: {
    forms: { inline: [""] },
    usage: "{link}`Note`, {link}`Note#Heading` or {link}`shown text <Note#Heading>`",
    body: (c) => {
      const t = target(c.body);
      return t.path === "" && t.fragment === "" ? "the link has no target. Write {link}`Note` or {link}`shown text <Note#Heading>`" : "";
    },
  },
  embed: {
    forms: { inline: [""] },
    attrs: { width: isSize, height: isSize },
    usage: "{embed}`deck.pdf#page=3`, {embed width=400}`diagram.png` or {embed}`alt text <diagram.png>`",
    body: (c) => (target(c.body).path === "" ? "the embed names no file. Write {embed}`deck.pdf#page=3` or {embed}`diagram.png`" : ""),
  },
  due: datePlugin("due"),
  start: datePlugin("start"),
  done: datePlugin("done"),
  time: {
    forms: { inline: [""] },
    usage: "{time}`16:00`",
    body: (c) => (validTime(c.body) ? "" : `"${c.body}" is not a time. Write HH:MM on a 24-hour clock, such as {time}\`16:00\``),
  },
  callout: {
    forms: { container: ["*"] },
    attrs: { fold: (v) => v === "open" || v === "closed" },
    arg: true,
    usage: ":::{callout:note} Title, or :::{callout:note fold=closed} Title to fold it, ended by :::",
  },
  schedule: {
    forms: { fence: ["list"] },
    usage: "a ```{schedule:list} block of term, course, status, from, to and limit lines",
    body: (c) => parseList(c.body).err,
  },
};

const names = Object.keys(plugins).sort();

/** "name" or "name:command". */
export const callName = (c: { name: string; command: string }) => (c.command ? `${c.name}:${c.command}` : c.name);

/** The value of an attribute, "" if it is not set. */
export const attrOf = (c: Call, key: string) => c.attrs.find(([k]) => k === key)?.[1] ?? "";

/** Sets c.err if the call is not one its plugin takes. */
export function check(c: Call): void {
  if (c.err) return;
  const p = plugins[c.name];
  if (!p) {
    c.err = `unknown plugin {${c.name}}. The plugins are ${names.join(", ")}`;
    return;
  }
  const cmds = p.forms[c.form];
  if (!cmds || !(cmds.includes(c.command) || (c.command !== "" && cmds.includes("*")))) {
    c.err = `{${callName(c)}} is not written this way. Use ${p.usage}`;
    return;
  }
  if (c.arg !== "" && !p.arg) {
    c.err = `{${callName(c)}} takes nothing after the braces. Use ${p.usage}`;
    return;
  }
  for (const [k, v] of c.attrs) {
    const ok = p.attrs?.[k];
    if (!ok) {
      c.err = `{${c.name}} takes no ${k}. Use ${p.usage}`;
      return;
    }
    if (!ok(v)) {
      c.err = `${k}=${v} is not allowed. Use ${p.usage}`;
      return;
    }
  }
  if (p.body) c.err = p.body(c);
}

const word = /^[a-z][a-z0-9-]*$/;

/** Reads the inside of a call's braces. */
export function parseHeader(h: string): Pick<Call, "name" | "command" | "attrs" | "err"> {
  const bad = (why: string) => ({ name: "", command: "", attrs: [], err: `bad plugin call {${h}}: ${why}` });
  const f = h.split(/\s+/).filter(Boolean);
  if (f.length === 0) return bad("it names no plugin");
  const colon = f[0].indexOf(":");
  const name = colon < 0 ? f[0] : f[0].slice(0, colon);
  const command = colon < 0 ? "" : f[0].slice(colon + 1);
  if (!word.test(name) || (colon >= 0 && !word.test(command))) {
    return bad("names are lower-case letters, digits and -, as in {name} or {name:command}");
  }
  const attrs: [string, string][] = [];
  for (const kv of f.slice(1)) {
    const eq = kv.indexOf("=");
    const k = eq < 0 ? kv : kv.slice(0, eq);
    const v = eq < 0 ? "" : kv.slice(eq + 1);
    if (eq < 0 || !word.test(k) || v === "" || /["'=]/.test(v)) return bad("attributes are key=value, as in width=400");
    if (attrs.some(([a]) => a === k)) return bad(`${k} is set twice`);
    attrs.push([k, v]);
  }
  return { name, command, attrs, err: "" };
}

/** Splits a link or embed body, "Note#Heading" or "shown text <Note#Heading>". */
export function target(body: string): { text: string; path: string; fragment: string } {
  let b = body.trim();
  let text = "";
  if (b.endsWith(">")) {
    const lt = b.lastIndexOf("<");
    if (lt >= 0) {
      text = b.slice(0, lt).trim();
      b = b.slice(lt + 1, -1);
    }
  }
  const hash = b.indexOf("#");
  const path = hash < 0 ? b : b.slice(0, hash);
  const fragment = hash < 0 ? "" : b.slice(hash + 1);
  return { text, path: path.trim(), fragment: fragment.trim() };
}

export interface List {
  term: string;
  course: string;
  status: "open" | "done" | "all";
  from: string;
  to: string;
  limit: number;
}

/** Reads a schedule:list body of "field: value" lines. err is "" when it is fine. */
export function parseList(body: string): { list: List; err: string } {
  const list: List = { term: "", course: "", status: "open", from: "", to: "", limit: 0 };
  const seen = new Set<string>();
  const lines = body.split(/\r\n|\r|\n/);
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].trim() === "") continue;
    const colon = lines[i].indexOf(":");
    const k = (colon < 0 ? lines[i] : lines[i].slice(0, colon)).trim();
    const v = colon < 0 ? "" : lines[i].slice(colon + 1).trim();
    if (colon < 0 || v === "") return { list, err: `line ${i + 1} is not field: value` };
    if (seen.has(k)) return { list, err: `${k} is set twice` };
    seen.add(k);
    switch (k) {
      case "term": list.term = v; break;
      case "course": list.course = v; break;
      case "status":
        if (v !== "open" && v !== "done" && v !== "all") return { list, err: "status is open, done or all" };
        list.status = v;
        break;
      case "from":
      case "to":
        if (!validDate(v)) return { list, err: `${k} is a date, YYYY-MM-DD` };
        list[k] = v;
        break;
      case "limit": {
        const n = /^[+-]?\d+$/.test(v) ? Number(v) : NaN;
        if (!(n >= 1 && n <= 100)) return { list, err: "limit is a number from 1 to 100" };
        list.limit = n;
        break;
      }
      default:
        return { list, err: `unknown field ${k}. The fields are term, course, status, from, to and limit` };
    }
  }
  return { list, err: "" };
}

/** Whether s is a real date written YYYY-MM-DD. */
export function validDate(s: string): boolean {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
  if (!m) return false;
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])];
  const t = new Date(Date.UTC(y, mo - 1, d));
  return t.getUTCFullYear() === y && t.getUTCMonth() === mo - 1 && t.getUTCDate() === d;
}

/** Whether s is a time of day written HH:MM. */
export const validTime = (s: string) => /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(s);

/** s in backticks, enough of them that none inside close it. */
export function codeSpan(s: string): string {
  let longest = 0;
  for (const m of s.matchAll(/`+/g)) longest = Math.max(longest, m[0].length);
  const tick = "`".repeat(longest + 1);
  if (s.startsWith("`") || s.endsWith("`") || (s.length > 1 && s[0] === " " && s[s.length - 1] === " " && s.trim() !== "")) s = " " + s + " ";
  return tick + s + tick;
}

export const roleCall = (header: string, body: string) => `{${header}}${codeSpan(body)}`;

/** Splits the inside of an Obsidian [[...]]: "target#fragment|alias". */
export function splitWiki(inner: string): { target: string; fragment: string; alias: string } {
  const bar = inner.indexOf("|");
  let target = bar < 0 ? inner : inner.slice(0, bar);
  const alias = bar < 0 ? "" : inner.slice(bar + 1).trim();
  if (target.endsWith("\\")) target = target.slice(0, -1); // [[a\|b]] in a table
  const hash = target.indexOf("#");
  const fragment = hash < 0 ? "" : target.slice(hash + 1).trim();
  if (hash >= 0) target = target.slice(0, hash);
  return { target: target.trim(), fragment, alias };
}

/** An Obsidian [[link]] written as a call. */
export function linkCall(inner: string): string {
  const { target: t, fragment, alias } = splitWiki(inner);
  let body = fragment ? `${t}#${fragment}` : t;
  if (alias) body = `${alias} <${body}>`;
  return roleCall("link", body);
}

/** An Obsidian ![[embed]] written as a call. */
export function embedCall(inner: string): string {
  const { target: t, fragment, alias } = splitWiki(inner);
  let body = fragment ? `${t}#${fragment}` : t;
  let header = "embed";
  const m = /^(\d+)(?:x(\d+))?$/.exec(alias);
  if (m) header += ` width=${m[1]}` + (m[2] ? ` height=${m[2]}` : "");
  else if (alias) body = `${alias} <${body}>`;
  return roleCall(header, body);
}

/** An Obsidian callout type as a callout command. */
export function calloutKind(s: string): string {
  const k = Array.from(s, (r) => (/[a-z0-9-]/.test(r) ? r : /[A-Z]/.test(r) ? r.toLowerCase() : "-")).join("");
  return word.test(k) ? k : "note";
}

/** The opening line of a callout, from Obsidian's head split as [type, fold, title]. */
export function calloutOpen(kind: string, fold: string, title: string): string {
  let h = "callout:" + calloutKind(kind);
  if (fold === "-") h += " fold=closed";
  else if (fold === "+") h += " fold=open";
  const t = title.trim();
  return `:::{${h}}` + (t ? " " + t : "");
}

export const msg = {
  math: "Obsidian math. Write {math}`x^2` inline, {math:display}`x^2` for a display, or a ```{math} block",
  mathBlock: "Obsidian display math. Write a ```{math} block",
  tasks: "Obsidian Tasks query. Write a ```{schedule:list} block",
  strayClose: "this ::: closes nothing",
  tooDeep: "containers nest at most 20 deep",
  link: (inner: string) => "Obsidian link. Write " + linkCall(inner),
  embed: (inner: string) => "Obsidian embed. Write " + embedCall(inner),
  date: (field: string, value: string) => "Obsidian task date. Write " + roleCall(field, value),
  callout: (kind: string, fold: string, title: string) => `Obsidian callout. Write ${calloutOpen(kind, fold, title)} and end it with :::`,
  unclosedFence: (c: Call) => "the ```{" + callName(c) + "} block is not closed",
  unclosed: (c: Call, colons: number) => `{${callName(c)}} is not closed. End it with a line of ${":".repeat(colons)}`,
};

/** Source quoted in a problem, shortened. */
export function clip(s: string): string {
  const r = Array.from(s.replace(/^[ \t\n]+|[ \t\n]+$/g, "").replace(/\n[ \t]*/g, " "));
  return r.length > 80 ? r.slice(0, 79).join("") + "…" : r.join("");
}
