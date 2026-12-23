// The checks on each plugin call. They follow internal/syntax/plugins.go, word for word in their
// messages, so the editor and the MCP tools say the same thing. Both read the plugins from one table.

import table from "../../../internal/syntax/plugins.json" with { type: "json" };
import { readDiagram } from "./diagram.ts";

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
  attrs?: Record<string, string>;         // the pattern each must match
  arg?: boolean;
  title?: string; // what to say when a block that needs a title has none
  in?: string;    // the plugin a block goes directly in, or "note" for the top level
  place?: string; // what to say when it is elsewhere
  usage: string;
  body?: string;    // the check in bodies the body must pass
  problem?: string; // what to say when it does not, BODY standing for it
}

const plugins: Record<string, Plugin> = table as unknown as Record<string, Plugin>;

/** The checks a plugin may ask of its body. */
const bodies: Record<string, (b: string) => boolean> = {
  text: (b) => b.trim() !== "",
  target: (b) => target(b).path !== "" || target(b).fragment !== "",
  file: (b) => target(b).path !== "",
  page: (b) => /\.html?$/i.test(target(b).path),
  date: (b) => validDate(b),
  time: (b) => validTime(b),
};

function checkBody(p: Plugin, c: Call): string {
  if (p.body === "schedule") return checkSchedule(c, p.usage);
  if (p.body === "diagram") return readDiagram(c.body).err;
  if (!p.body || bodies[p.body](c.body)) return "";
  return p.problem!.replace("BODY", () => c.body);
}

/** Checks a schedule call's code, text after its braces and body. */
function checkSchedule(c: Call, usage: string): string {
  if (c.command === "course") {
    return attrOf(c, "code") === "" ? "the course has no code. Write :::{schedule:course code=CS451} Data-Intensive Distributed Computing" : "";
  }
  if (c.arg !== "") return `{${callName(c)}} takes nothing after the braces. Use ${usage}`;
  if (c.attrs.length) return `{${callName(c)}} takes no ${c.attrs[0][0]}. Use ${usage}`;
  return c.command === "info" ? parseInfo(c.body).err : parseList(c.body).err;
}

const names = Object.keys(plugins).sort();

/** "name" or "name:command". */
export const callName = (c: { name: string; command: string }) => (c.command ? `${c.name}:${c.command}` : c.name);

/** The value of an attribute, "" if it is not set. */
export const attrOf = (c: Call, key: string) => c.attrs.find(([k]) => k === key)?.[1] ?? "";

/** Sets c.err if the call is not one its plugin takes. */
export function check(c: Call): void {
  if (c.err) return;
  const p = Object.hasOwn(plugins, c.name) ? plugins[c.name] : undefined;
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
  if (c.arg === "" && p.title) {
    c.err = p.title;
    return;
  }
  for (const [k, v] of c.attrs) {
    const allowed = p.attrs && Object.hasOwn(p.attrs, k) ? p.attrs[k] : undefined;
    if (!allowed) {
      c.err = `{${c.name}} takes no ${k}. Use ${p.usage}`;
      return;
    }
    if (!new RegExp(allowed).test(v)) {
      c.err = `${k}=${v} is not allowed. Use ${p.usage}`;
      return;
    }
  }
  c.err = checkBody(p, c);
}

/** Why a fine call may not be in what is around it: the plugin whose block it is directly in,
 * "note" at the top level, "" elsewhere. */
export function misplaced(c: Call, around: string): string {
  const p = Object.hasOwn(plugins, c.name) ? plugins[c.name] : undefined;
  return !c.err && p?.in && p.in !== around ? p.place! : "";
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

/** What a schedule:info block says about its course. A link is to the web if web is set, else
 * to a note or file in the vault. */
export interface Info {
  links: { text: string; target: string; web: boolean }[];
  weights: { row: string; share: string }[];
}

/** Reads a schedule:info body of "link: text | target" and "weight: row | share" lines. err is ""
 * when it is fine. */
export function parseInfo(body: string): { info: Info; err: string } {
  const info: Info = { links: [], weights: [] };
  const rows = new Set<string>();
  const lines = body.split(/\r\n|\r|\n/);
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  const cut = (s: string, sep: string): [string, string, boolean] => {
    const i = s.indexOf(sep);
    return i < 0 ? [s.trim(), "", false] : [s.slice(0, i).trim(), s.slice(i + 1).trim(), true];
  };
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].trim() === "") continue;
    const [k, v, colon] = cut(lines[i], ":");
    if (!colon || v === "") return { info, err: `line ${i + 1} is not field: value` };
    const [a, b, bar] = cut(v, "|");
    switch (k) {
      case "link": {
        if (!bar || a === "" || b === "") return { info, err: `line ${i + 1}: write link: shown text | https://example.com or a note in the vault` };
        const scheme = /^[A-Za-z][A-Za-z0-9+.-]*:/.exec(b)?.[0].toLowerCase();
        if (scheme && scheme !== "http:" && scheme !== "https:") {
          return { info, err: `line ${i + 1}: a link is a web address starting https:// or a note in the vault` };
        }
        info.links.push({ text: a, target: b, web: !!scheme });
        break;
      }
      case "weight":
        if (!bar || a === "" || b === "") return { info, err: `line ${i + 1}: write weight: row | share, such as weight: Assignments | 40%` };
        if (rows.has(a)) return { info, err: `${a} is a weight row twice` };
        rows.add(a);
        info.weights.push({ row: a, share: b });
        break;
      default:
        return { info, err: `unknown field ${k}. The fields are link and weight` };
    }
  }
  return { info, err: "" };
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
  courseTop: "a course goes at the top level of the note, not inside a list, quote or other block",
  infoOutside: "{schedule:info} goes inside a :::{schedule:course} block",
  infoTwice: "the course already has a {schedule:info} block",
  weightPlace: "{weight} goes on a deadline: a task line in a :::{schedule:course} block",
  weightTwice: "a deadline counts toward one weight row",
  stepCount: "{steps} holds 1 to 12 steps, each a :::{step} Title block",
  weightNoRows: "the course has no weight rows. Add weight lines to its {schedule:info} block",
  dateBelow: (name: string) => `{${name}} goes on the first line of its task`,
  dateTwice: (name: string) => `a task has one {${name}}`,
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
