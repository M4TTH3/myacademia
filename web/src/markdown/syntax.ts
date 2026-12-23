// The markdown-it plugin for the note syntax. It follows internal/syntax, and the cases in
// internal/syntax/testdata/cases.json test both.
//
//   {name:command key=value}`body`   "call" tokens, inline
//   ```{name ...} argument           a fence becomes "call_fence"
//   :::{name ...} argument           "call_open", the markdown inside, "call_close"
//   - [x] Task                       list items get meta.task
//   --- front matter ---             kept out of the page
//   <br>                             a line break, other raw HTML stays text
//
// Obsidian syntax the notes no longer use becomes "old" tokens, inline, or "old_block",
// each with what to write instead. Every problem is also listed in env.problems.
// It only makes tokens. render.tsx builds React elements from them, never an HTML string.

import type { Env, MarkdownIt, StateBlock, StateCore, StateInline, Token } from "markdown-it";
type InlineRule = (state: StateInline, silent: boolean) => boolean;
type BlockRule = (state: StateBlock, startLine: number, endLine: number, silent: boolean) => boolean;
import { slugify } from "../lib/paths.ts";
import { attrOf, check, clip, misplaced, msg, parseHeader, parseInfo, splitWiki, target, type Call } from "./plugins.ts";
import { fit, readDiagram } from "./diagram.ts";
import { column, Inside, maxDepth, Reader } from "./closing.ts";

export interface TaskInfo {
  char: string;     // the character between the brackets
  checked: boolean;
  line: number;     // the source line of the task, counted from 0
}

export interface Heading {
  level: number;
  text: string;
  id: string;
  question?: number; // the number of a question, which counts as a heading of level 2
}

export interface Problem {
  line: number; // from 1
  text: string;
  message: string;
}

/** What a call token carries. problem is set when the call is fine but its block is not closed. */
export interface CallMeta {
  call: Call;
  line: number;
  problem?: string;
  text?: string; // a container's opening line, for problems
  question?: number; // the number of a question, or of the one a box is in
  box?: number;      // the box's number in its question
}

export interface OldMeta {
  text: string;
  message: string;
}

/** A token's meta, typed by the rule that set it. */
export function meta<T>(t: Token): T {
  return t.meta as unknown as T;
}

function setMeta<T>(t: Token, v: T): void {
  t.meta = v as unknown as Token["meta"];
}

export function attr(t: Token, name: string): string {
  const v = t.attrGet(name);
  return v === null ? "" : String(v);
}

export interface ParseEnv extends Env {
  headings?: Heading[];
  frontMatter?: string;
  problems?: Problem[];
  lines?: string[];
  unclosed?: Problem[];
  lastDollar?: number; // the last line that ends with $$
  tableAt?: number;    // the line a table ended a paragraph at
  base?: number;       // where an image's alt text starts in its paragraph
  depth?: number;      // how many containers the parser is in
  lists?: number;      // and lists
}

const SPACE = (c: number) => c === 0x20 || c === 0x09 || c === 0x0a || c === 0x0d;

/** The source lines, split as markdown splits them. */
function srcLines(state: { src: string; env: ParseEnv }): string[] {
  return (state.env.lines ??= state.src.split(/\r\n|\r|\n/));
}

/** A line without its blockquote markers and leading spaces, as problems quote it. */
function lineText(lines: string[], n: number): string {
  return unquote(lines[n] ?? "")[1].replace(/^[ \t]+/, "");
}

/** Drops a line's blockquote markers and returns how many it had. */
function unquote(l: string): [number, string] {
  let depth = 0;
  let i = 0;
  for (;;) {
    let j = i;
    while (j < l.length && (l[j] === " " || l[j] === "\t")) j++;
    if (j >= l.length || l[j] !== ">") break;
    j++;
    if (j < l.length && (l[j] === " " || l[j] === "\t")) j++;
    i = j;
    depth++;
  }
  return [depth, l.slice(i)];
}

function problem(env: ParseEnv, line: number, text: string, message: string): void {
  (env.problems ??= []).push({ line, text: clip(text), message });
}

/** YAML front matter: a "---" block on the first line of the note. */
function frontMatter(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (startLine !== 0 || state.blkIndent !== 0 || state.bMarks[0] !== 0) return false;
  const lineText = (n: number) => state.src.slice(state.bMarks[n], state.eMarks[n]);
  if (lineText(0).trimEnd() !== "---") return false;
  let end = 1;
  for (; end < endLine; end++) {
    const t = lineText(end).trimEnd();
    if (t === "---" || t === "...") break;
  }
  if (end >= endLine) return false;
  if (silent) return true;
  const token = state.push("front_matter", "", 0);
  token.hidden = true;
  token.block = true;
  token.content = state.src.slice(state.bMarks[1], state.bMarks[end]);
  token.map = [0, end + 1];
  (state.env as ParseEnv).frontMatter = token.content;
  state.line = end + 1;
  return true;
}

const lineAt = (state: StateBlock, n: number) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]);
const colonOpen = /^(:{3,})\{/;
const colonClose = /^:{3,}[ \t]*$/;

/** Line n as Go's reader has it in the block the parser is in: the whole line, read from the
 * column that block's text starts at. A tab markdown-it leaves after a quote marker has had one
 * column taken by the marker. */
function readerAt(state: StateBlock, n: number): Reader {
  const start = state.src.lastIndexOf("\n", state.bMarks[n] - 1) + 1;
  const s = state.src.slice(start, state.eMarks[n]) + (state.src[state.eMarks[n]] === "\n" ? "\n" : "");
  let i = state.bMarks[n] - start;
  const want = column(s, i) + (s[i - 1] === ">" && s[i] === "\t" ? 1 : 0) + state.blkIndent;
  while ((s[i] === " " || s[i] === "\t") && column(s, i + 1) <= want) i++;
  const at = column(s, i);
  return at < want && s[i] === "\t" ? new Reader(s, i + 1, column(s, i + 1) - want) : new Reader(s, i, 0);
}

/** The last line of the note that ends with $$, -1 if none does. */
function lastDollar(state: StateBlock): number {
  const env = state.env as ParseEnv;
  if (env.lastDollar === undefined) {
    const lines = srcLines(state);
    let n = lines.length - 1;
    while (n >= 0 && !endsDollar(lines[n])) n--;
    env.lastDollar = n;
  }
  return env.lastDollar;
}

/** Reads "{name:command key=value} argument" into a call. */
function headerCall(form: Call["form"], s: string): Call {
  const end = s.indexOf("}");
  if (end < 0) return { form, name: "", command: "", attrs: [], arg: "", body: "", err: `bad plugin call ${clip(s)}: the braces are not closed` };
  return { form, arg: s.slice(end + 1).trim(), body: "", ...parseHeader(s.slice(1, end)) };
}

/** :::{name} containers, closed by a line of at least as many colons. They nest. */
function container(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4) return false;
  const first = lineAt(state, startLine);
  const m = colonOpen.exec(first);
  if (!m) return false;
  if (silent) return true;
  const colons = m[1].length;
  const env = state.env as ParseEnv;
  const outer = env.depth ?? 0;
  if (outer >= maxDepth) {
    oldBlock(state, startLine, startLine + 1, first, msg.tooDeep);
    return true;
  }

  // Find the closing line as Go's parser does, following the blocks opened in the container.
  const inside = new Inside(colons, outer);
  let next = startLine + 1;
  let closed = false;
  for (; next < endLine; next++) {
    const blank = state.bMarks[next] + state.tShift[next] >= state.eMarks[next];
    // goldmark ends the lists around it after an empty item and a blank line in it.
    if (!blank && env.lists && inside.endsLists()) break;
    // A line left of the container, or one an outer quote found lazy, goes on with a paragraph
    // if one is open, and closes nothing. If none is, the container ends there, found below.
    if (state.sCount[next] < 0) continue;
    if (!blank && state.sCount[next] < state.blkIndent) continue;
    if (inside.read(readerAt(state, next), next, lastDollar(state) > next)) {
      closed = true;
      break;
    }
  }

  const call = headerCall("container", first.slice(colons));
  check(call);
  const cm: CallMeta = { call, line: startLine + 1, text: first };
  if (call.err) problem(env, startLine + 1, first, call.err);

  const oldParent = state.parentType;
  const oldLineMax = state.lineMax;
  state.parentType = "container" as typeof state.parentType;
  state.lineMax = next;

  const open = state.push("call_open", "div", 1);
  open.block = true;
  setMeta(open, cm);
  if (call.arg) {
    const titleOpen = state.push("call_title_open", "div", 1);
    titleOpen.map = [startLine, startLine + 1];
    const inline = state.push("inline", "", 0);
    inline.content = call.arg;
    inline.map = [startLine, startLine + 1];
    inline.children = [];
    state.push("call_title_close", "div", -1);
  }
  state.line = startLine + 1;
  env.depth = outer + 1;
  state.md.block.tokenize(state, startLine + 1, next);
  env.depth = outer;
  if (state.line < next) {
    // It ends at a line left of it, or a lazy one, that no paragraph in it took.
    next = state.line;
    closed = false;
  }
  const close = state.push("call_close", "div", -1);
  close.block = true;
  open.map = [startLine, closed ? next + 1 : next];
  if (!closed) {
    cm.problem = msg.unclosed(call, colons);
    (env.unclosed ??= []).push({ line: startLine + 1, text: first, message: cm.problem });
  }

  state.parentType = oldParent;
  state.lineMax = oldLineMax;
  state.line = closed ? next + 1 : next;
  return true;
}

/** A line of colons that closes no container. */
function strayClose(state: StateBlock, startLine: number, _endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4) return false;
  const t = lineAt(state, startLine);
  if (!colonClose.test(t)) return false;
  if (silent) return true;
  oldBlock(state, startLine, startLine + 1, t, msg.strayClose);
  return true;
}

function oldBlock(state: StateBlock, start: number, end: number, text: string, message: string): void {
  const token = state.push("old_block", "div", 0);
  token.block = true;
  token.map = [start, end];
  token.content = state.getLines(start, end, state.blkIndent, false).replace(/\n$/, "");
  setMeta<OldMeta>(token, { text, message });
  problem(state.env as ParseEnv, start + 1, text, message);
  state.line = end;
}

const endsDollar = (s: string) => s.replace(/[ \t]+$/, "").endsWith("$$");

/** Obsidian display math: a line starting $$, up to a line ending $$, or $$…$$ alone on one
 * line. A $$ line with no line after it anywhere in the note ending $$ is text. */
function oldMathBlock(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4) return false;
  const pos = state.bMarks[startLine] + state.tShift[startLine];
  if (!state.src.startsWith("$$", pos)) return false;
  const first = state.src.slice(pos + 2, state.eMarks[startLine]).trim();
  let next = startLine;
  if (first.endsWith("$$")) {
    if (first.length < 3) return false; // "$$$$" or "$$ $$"
  } else {
    if (first.includes("$$")) return false; // $$a$$ followed by text
    if (lastDollar(state) <= startLine) return false;
    for (next = startLine + 1; next < endLine; next++) {
      const at = state.bMarks[next] + state.tShift[next];
      const max = state.eMarks[next];
      if (at < max && state.sCount[next] < state.blkIndent) {
        next--; // not closed, and this line is not in it
        break;
      }
      if (endsDollar(state.src.slice(at, max))) break;
    }
  }
  if (silent) return true;
  oldBlock(state, startLine, Math.min(next + 1, endLine), lineAt(state, startLine), msg.mathBlock);
  return true;
}

/** The run of s[i] starting at i. */
function runOf(s: string, i: number): number {
  let n = 1;
  while (i + n < s.length && s[i + n] === s[i]) n++;
  return n;
}

/** The run of exactly n backticks that closes a code span, or -1. */
function codeClose(s: string, from: number, n: number, max: number): number {
  for (let i = from; i < max;) {
    if (s[i] !== "`") {
      i++;
      continue;
    }
    const m = runOf(s, i);
    if (m === n && i + m <= max) return i;
    i += m;
  }
  return -1;
}

/** A code span's content, as CommonMark reads it. */
function codeText(s: string): string {
  s = s.replace(/\n/g, " ");
  if (s.length >= 2 && s[0] === " " && s[s.length - 1] === " " && s.replace(/^ +| +$/g, "") !== "") s = s.slice(1, -1);
  return s;
}

/** {name:command key=value}`body`. */
function callRule(state: StateInline, silent: boolean): boolean {
  const s = state.src;
  const i = state.pos;
  if (s.charCodeAt(i) !== 0x7b /* { */) return false;
  let j = i + 1;
  while (j < state.posMax && !"{}`\n".includes(s[j])) j++;
  if (j + 1 >= state.posMax || s[j] !== "}" || s[j + 1] !== "`") return false;
  const k = j + 1;
  const n = runOf(s, k);
  const c = codeClose(s, k + n, n, state.posMax);
  if (c < 0) return false;
  if (!silent) {
    // As CommonMark has it, a paragraph's lines start at their first non-space.
    const body = codeText(s.slice(k + n, c).replace(/\n[ \t]+/g, "\n"));
    const call: Call = { form: "inline", arg: "", body, ...parseHeader(s.slice(i + 1, j)) };
    check(call);
    const token = state.push("call", "", 0);
    token.content = s.slice(i, c + n);
    setMeta(token, { call, line: 0, offset: offset(state, i) });
  }
  state.pos = c + n;
  return true;
}

/** Obsidian [[links]] and ![[embeds]]. */
function oldLink(state: StateInline, silent: boolean): boolean {
  const src = state.src;
  let pos = state.pos;
  let embed = false;
  if (src.charCodeAt(pos) === 0x21 /* ! */) {
    embed = true;
    pos++;
  }
  if (!src.startsWith("[[", pos)) return false;
  const start = pos + 2;
  // The inside has no brackets, so the scan stops at the first one.
  let end = start;
  while (end < state.posMax && !"[]\n".includes(src[end])) end++;
  if (!src.startsWith("]]", end) || end + 2 > state.posMax) return false;
  const inner = src.slice(start, end);
  if (!inner.trim() || /[[\]\n]/.test(inner)) return false;
  const w = splitWiki(inner);
  if (!w.target && (embed || !w.fragment)) return false; // ![[#x]] and [[|x]] stay text
  if (!silent) oldToken(state, state.pos, end + 2, embed ? msg.embed(inner) : msg.link(inner));
  state.pos = end + 2;
  return true;
}

/** For each inline parse, from where a $ or $$ was found that nothing after it closes. A later
 * one cannot be closed either, so notes with many $ stay fast. */
const noMath = new WeakMap<StateInline, { single: number; dbl: number }>();

/** Obsidian $inline$ and $$display$$ math. Pandoc's rule, as Obsidian has it: no space after the
 * opening $, none before the closing $ and no digit after it. So "$5 and $10" is text. */
function oldMath(state: StateInline, silent: boolean): boolean {
  const src = state.src;
  const pos = state.pos;
  if (src.charCodeAt(pos) !== 0x24 /* $ */) return false;
  let nm = noMath.get(state);
  if (!nm) noMath.set(state, (nm = { single: Infinity, dbl: Infinity }));
  if (src.charCodeAt(pos + 1) === 0x24) {
    if (pos >= nm.dbl) return false;
    const end = src.indexOf("$$", pos + 2);
    if (end < 0 || end + 2 > state.posMax) {
      nm.dbl = pos;
      return false;
    }
    if (!src.slice(pos + 2, end).trim()) return false;
    if (!silent) oldToken(state, pos, end + 2, msg.math);
    state.pos = end + 2;
    return true;
  }
  if (pos + 1 >= state.posMax || SPACE(src.charCodeAt(pos + 1)) || pos >= nm.single) return false;
  let i = pos + 1;
  for (; i < state.posMax; i++) {
    const c = src.charCodeAt(i);
    if (c === 0x5c /* \ */) {
      i++;
      continue;
    }
    if (c === 0x24) {
      const after = src.charCodeAt(i + 1);
      if (!SPACE(src.charCodeAt(i - 1)) && !(i + 1 < src.length && after >= 0x30 && after <= 0x39)) break;
    }
  }
  if (i >= state.posMax) {
    nm.single = pos;
    return false;
  }
  if (!silent) oldToken(state, pos, i + 1, msg.math);
  state.pos = i + 1;
  return true;
}

function oldToken(state: StateInline, from: number, to: number, message: string): void {
  const token = state.push("old", "", 0);
  token.content = state.src.slice(from, to);
  setMeta(token, { text: token.content, message, offset: offset(state, from) });
}

/** Where i is in the paragraph, in an image's alt text too, which is parsed on its own. */
function offset(state: StateInline, i: number): number {
  return ((state.env as ParseEnv).base ?? 0) + i;
}

/** markdown-it's image rule, noting where the alt text starts. */
function image(rule: InlineRule): InlineRule {
  return (state, silent) => {
    const env = state.env as ParseEnv;
    const outer = env.base;
    env.base = (outer ?? 0) + state.pos + 2;
    try {
      return rule(state, silent);
    } finally {
      env.base = outer;
    }
  };
}

/** <br>, the one piece of raw HTML notes commonly need (in table cells). */
function lineBreak(state: StateInline, silent: boolean): boolean {
  if (state.src.charCodeAt(state.pos) !== 0x3c /* < */) return false;
  const m = /^<br\s*\/?>/i.exec(state.src.slice(state.pos, state.pos + 8));
  if (!m) return false;
  if (!silent) state.push("hardbreak", "br", 0);
  state.pos += m[0].length;
  return true;
}

const calloutHead = /^\[!([^\] \t]+)\]([+-]?)[ \t]*([^\n]*)$/;
const taskHead = /^\[([^\]])\](?:[ \t]+|$)/;

/** After block parsing: fences become calls, list items become tasks, Obsidian callouts are marked. */
function blocks(state: StateCore): void {
  const tokens = state.tokens;
  const env = state.env as ParseEnv;
  const lines = srcLines(state);
  const open: string[] = []; // the list items and quotes a token is in
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type === "fence") fence(env, lines, t, open[open.length - 1] === "item");
    else if (t.type === "list_item_open") task(tokens, i);
    else if (t.type === "blockquote_open") oldCallout(state, i, lines);
    if (t.type === "list_item_open" || t.type === "blockquote_open") open.push(t.type === "list_item_open" ? "item" : "quote");
    else if (t.type === "list_item_close" || t.type === "blockquote_close") open.pop();
  }
  for (const u of env.unclosed ?? []) problem(env, u.line, u.text, u.message);
  env.unclosed = [];
}

/** A fenced block: a ```{name} call, an Obsidian Tasks query, or code. In a list item a blank
 * line of the body is empty, as CommonMark has it, where markdown-it keeps its spaces. */
function fence(env: ParseEnv, lines: string[], t: Token, inItem: boolean): void {
  const info = t.info.trim();
  const start = t.map ? t.map[0] : 0;
  const text = lineText(lines, start);
  if (info.startsWith("{")) {
    const call = headerCall("fence", info);
    call.body = (inItem ? t.content.replace(/^[ \t]+$/gm, "") : t.content).replace(/\n$/, "");
    check(call);
    // Closed when its lines are more than the opening line and its body.
    const body = t.content === "" ? 0 : t.content.split("\n").length - (t.content.endsWith("\n") ? 1 : 0);
    const closed = t.map !== null && t.map[1] - t.map[0] - 1 > body;
    if (!call.err && !closed) call.err = msg.unclosedFence(call);
    t.type = "call_fence";
    setMeta<CallMeta>(t, { call, line: start + 1 });
    if (call.err) problem(env, start + 1, text, call.err);
  } else if (info.split(/\s+/)[0] === "tasks") {
    t.type = "old_fence";
    setMeta<OldMeta>(t, { text, message: msg.tasks });
    problem(env, start + 1, text, msg.tasks);
  }
}

function task(tokens: Token[], i: number): void {
  const item = tokens[i];
  const para = tokens[i + 1];
  const inline = tokens[i + 2];
  if (para?.type !== "paragraph_open" || inline?.type !== "inline" || !item.map) return;
  const m = taskHead.exec(inline.content);
  if (!m) return;
  inline.content = inline.content.slice(m[0].length);
  // Calls after a marker split over two lines, "[" and "]", stay on the second line.
  inline.meta = { ...(inline.meta ?? {}), task: true, lines: m[1] === "\n" ? 1 : 0 };
  item.meta = { ...(item.meta ?? {}), task: { char: m[1], checked: m[1] !== " ", line: item.map[0] } satisfies TaskInfo };
}

/** A blockquote whose first line is "[!type] Title" was an Obsidian callout. */
function oldCallout(state: StateCore, i: number, lines: string[]): void {
  const tokens = state.tokens;
  const para = tokens[i + 1];
  const inline = tokens[i + 2];
  if (para?.type !== "paragraph_open" || inline?.type !== "inline" || !inline.map) return;
  const nl = inline.content.indexOf("\n");
  const first = nl < 0 ? inline.content : inline.content.slice(0, nl);
  const m = calloutHead.exec(first.trim());
  if (!m) return;
  const text = lineText(lines, inline.map[0]);
  const message = msg.callout(m[1], m[2], m[3]);
  const token = new state.Token("old_block", "div", 0);
  token.block = true;
  token.map = [inline.map[0], inline.map[0] + 1];
  token.content = "";
  setMeta<OldMeta>(token, { text, message });
  tokens.splice(i + 1, 0, token);
  problem(state.env as ParseEnv, inline.map[0] + 1, text, message);
}

const dateMarks: [string, string][] = [["📅", "due"], ["✅", "done"], ["🛫", "start"], ["⏰", "time"]];
const dateRE = /(📅|✅|🛫|⏰)\uFE0F?[ \t]*(?:(\d{4}-\d{2}-\d{2})|(\d{1,2}):(\d{2})(?:[ \t]?([aApP][mM]))?\b)/gu;

/** "19", "00" and an optional am or pm as "19:00". */
function clock(h: string, m: string, ampm: string): string {
  let hour = Number(h);
  const min = Number(m);
  if (min > 59) return "";
  if (ampm) {
    if (hour < 1 || hour > 12) return "";
    hour %= 12;
    if (ampm.toLowerCase() === "pm") hour += 12;
  } else if (hour > 23) return "";
  return `${String(hour).padStart(2, "0")}:${String(min).padStart(2, "0")}`;
}

const isQuestion = (t: Token) => t.type === "call_open" && t.level === 0 && meta<CallMeta>(t).call.name === "question" && !meta<CallMeta>(t).call.err;

/** After inline parsing: lines for calls, Obsidian dates on tasks, and the ids of headings and
 * questions. */
function inlines(state: StateCore): void {
  const tokens = state.tokens;
  const env = state.env as ParseEnv;
  const headings: Heading[] = (env.headings = []);
  const used = new Map<string, number>();
  let questions = 0;
  let at = 0; // the line of the last block with one, for table cells, which have none
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.map) at = t.map[0];
    if (t.type === "inline" && t.children) {
      if (t.meta?.task) t.children = tidyDates(oldDates(state, t.children));
      lineCalls(env, t, at + (meta<{ lines?: number } | null>(t)?.lines ?? 0));
    }
    const question = isQuestion(t);
    const title = tokens[question ? i + 2 : i + 1]; // a question's is in a block of its own
    if ((question || t.type === "heading_open") && title?.type === "inline") {
      const text = plainText(title.children ?? []).trim();
      let id = slugify(text);
      const n = used.get(id) ?? 0;
      used.set(id, n + 1);
      if (n) id += "-" + n;
      t.attrSet("id", id);
      if (question) headings.push({ level: 2, text, id, question: (meta<CallMeta>(t).question = ++questions) });
      else headings.push({ level: Number(t.tag.slice(1)), text, id });
    }
  }
  env.problems?.sort((a, b) => a.line - b.line);
}

/** Gives each call and old token in an inline token its line, and lists the problems. A task
 * date has no offset of its own, so it is found in the text after the token before it. */
function lineCalls(env: ParseEnv, inline: Token, base: number): void {
  const src = inline.content;
  // Offsets mostly rise, so the newlines are counted on from the last one.
  let lo = 0;
  let ln = 0;
  const lineOf = (off: number) => {
    if (off < lo) lo = ln = 0;
    for (let i = src.indexOf("\n", lo); i >= 0 && i < off; i = src.indexOf("\n", i + 1)) ln++;
    lo = off;
    return base + 1 + ln;
  };
  let at = 0;
  const visit = (children: Token[]) => {
    for (const c of children) {
      if (c.type === "image" && c.children) visit(c.children);
      if (c.type !== "call" && c.type !== "old") continue;
      let off = meta<{ offset?: number }>(c).offset;
      if (off === undefined) off = Math.max(src.indexOf(c.content, at), 0);
      at = off + c.content.length;
      const line = lineOf(off);
      if (c.type === "call") {
        const cm = meta<CallMeta>(c);
        cm.line = line;
        if (cm.call.err) problem(env, line, c.content, cm.call.err);
      } else {
        const om = meta<OldMeta>(c);
        problem(env, line, om.text, om.message);
      }
    }
  };
  visit(inline.children ?? []);
}

/** How many steps a {steps} block takes. */
const maxSteps = 12;

/** Where a call is, for the checks that need the calls around it. */
interface Site {
  cm: CallMeta;
  text: string;    // the source problems quote
  course: number;  // the site of the course it is in, -1 if none
  top: boolean;    // a block at the top level of the note
  in: string;      // the plugin whose block it is directly in, "note" at the top level
  of: number;      // the site of that block, -1 if none
  task: boolean;   // an inline call on a task's first line, not in an image
  below: boolean;  // an inline call further down in a task's list item, not in an image
}

const isCourse = (c: Call) => c.form === "container" && c.name === "schedule" && c.command === "course";

/** After inline parsing, as in Go: a question, box and the like are where they go, a diagram fits
 * the steps that share it, a course is at the top level with a code no other course has,
 * each course has at most one info block, a task has its dates once, on its first line, and a
 * weight on a deadline names a row of its course. A course's rows may come after its deadlines, so
 * weights are checked last. */
function courses(state: StateCore): void {
  const env = state.env as ParseEnv;
  const lines = srcLines(state);
  const sites: Site[] = [];
  let course = -1;
  const items: boolean[] = []; // the list items around, and whether each is a task or in one
  const open: { in: string; of: number }[] = []; // the blocks around: the plugin of each that is a call's, and its site
  const around = () => open[open.length - 1] ?? { in: "note", of: -1 };
  const visit = (children: Token[], taskLine: number, image: boolean) => {
    for (const c of children) {
      if (c.type === "image" && c.children) visit(c.children, taskLine, true);
      if (c.type !== "call") continue;
      const cm = meta<CallMeta>(c);
      const first = taskLine > 0 && cm.line === taskLine;
      sites.push({ cm, text: c.content, course, top: false, in: "", of: -1, task: first && !image, below: !first && !image && !!items[items.length - 1] });
    }
  };
  for (const t of state.tokens) {
    if (t.nesting < 0) open.pop();
    if (t.type === "list_item_open") items.push(!!t.meta?.task || !!items[items.length - 1]);
    else if (t.type === "list_item_close") items.pop();
    else if (t.type === "call_open") {
      const cm = meta<CallMeta>(t);
      sites.push({ cm, text: cm.text ?? "", course, top: t.level === 0, ...around(), task: false, below: false });
      if (t.level === 0 && isCourse(cm.call)) course = sites.length - 1;
    } else if (t.type === "call_close" && t.level === 0) {
      course = -1;
    } else if (t.type === "call_fence") {
      const cm = meta<CallMeta>(t);
      sites.push({ cm, text: lineText(lines, cm.line - 1), course, top: t.level === 0, ...around(), task: false, below: false });
    } else if (t.type === "inline" && t.children) {
      visit(t.children, t.meta?.task && t.map ? t.map[0] + 1 : 0, false);
    }
    if (t.nesting > 0) open.push(t.type === "call_open" ? { in: meta<CallMeta>(t).call.name, of: sites.length - 1 } : { in: "", of: -1 });
  }
  const fail = (s: Site, message: string) => {
    s.cm.call.err = message;
    problem(env, s.cm.line, s.text, message);
  };
  for (const s of sites) {
    const message = misplaced(s.cm.call, s.in);
    if (message) fail(s, message);
  }
  number(state.tokens);
  const steps = new Map<number, number>(); // how many each block has, by its site
  for (const s of sites) {
    const c = s.cm.call;
    if (c.form === "container" && c.name === "step" && s.in === "steps") steps.set(s.of, (steps.get(s.of) ?? 0) + 1);
  }
  sites.forEach((s, i) => {
    const c = s.cm.call;
    const n = steps.get(i) ?? 0;
    if (c.err) return;
    if (c.name === "steps" && (n === 0 || n > maxSteps)) fail(s, msg.stepCount);
    else if (c.name === "diagram") {
      const message = fit(readDiagram(c.body), steps.get(s.of) ?? 0);
      if (message) fail(s, message);
    }
  });
  const info = new Map<number, { bad: boolean; rows: Set<string> }>();
  const codes = new Set<string>();
  for (const s of sites) {
    const c = s.cm.call;
    if (isCourse(c)) {
      if (c.err) continue;
      const code = attrOf(c, "code").toUpperCase();
      if (!s.top) fail(s, msg.courseTop);
      else if (codes.has(code)) fail(s, `${attrOf(c, "code")} is already a course in this note`);
      else codes.add(code);
    } else if (c.form === "fence" && c.name === "schedule" && c.command === "info") {
      if (s.course < 0) {
        if (!c.err) fail(s, msg.infoOutside);
      } else if (info.has(s.course)) {
        if (!c.err) fail(s, msg.infoTwice);
      } else {
        info.set(s.course, { bad: !!c.err, rows: new Set(c.err ? [] : parseInfo(c.body).info.weights.map((w) => w.row)) });
      }
    }
  }
  const dated = new Set<string>();
  for (const s of sites) {
    const c = s.cm.call;
    if (c.form !== "inline" || !dateNames.has(c.name) || c.err) continue;
    const key = `${s.cm.line} ${c.name}`;
    if (s.below) fail(s, msg.dateBelow(c.name));
    else if (s.task && dated.has(key)) fail(s, msg.dateTwice(c.name));
    else if (s.task) dated.add(key);
  }
  const weighed = new Set<number>();
  for (const s of sites) {
    const c = s.cm.call;
    if (c.form !== "inline" || c.name !== "weight" || c.err) continue;
    if (s.course < 0 || !s.task) fail(s, msg.weightPlace);
    else if (weighed.has(s.cm.line)) fail(s, msg.weightTwice);
    else {
      weighed.add(s.cm.line);
      const rows = info.get(s.course);
      const row = c.body.trim();
      if (rows?.bad) continue;
      if (!rows) fail(s, msg.weightNoRows);
      else if (!rows.rows.has(row)) fail(s, `"${row}" is not a weight row of the course. Use a row its weight lines name`);
    }
  }
  env.problems?.sort((a, b) => a.line - b.line);
}

/** Numbers the boxes of each question. */
function number(tokens: Token[]): void {
  let question = 0;
  let box = 0;
  for (const t of tokens) {
    if (t.type === "call_close" && t.level === 0) question = 0;
    if (t.type !== "call_open") continue;
    const cm = meta<CallMeta>(t);
    if (t.level === 0) [question, box] = [cm.question ?? 0, 0];
    else if (question && cm.call.name === "box" && !cm.call.err) [cm.question, cm.box] = [question, ++box];
  }
}

/** Splits Obsidian task dates out of a task's text into old tokens. */
function oldDates(state: StateCore, children: Token[]): Token[] {
  const out: Token[] = [];
  for (const c of children) {
    if (c.type !== "text" || !/📅|✅|🛫|⏰/u.test(c.content)) {
      out.push(c);
      continue;
    }
    let last = 0;
    for (const m of c.content.matchAll(dateRE)) {
      const field = dateMarks.find(([mark]) => mark === m[1])![1];
      let value = m[2] ?? "";
      if (field === "time") {
        if (m[2]) continue;
        value = clock(m[3], m[4], m[5] ?? "");
        if (!value) continue;
      } else if (!m[2]) continue;
      if (m.index > last) out.push(textToken(state, c.content.slice(last, m.index)));
      const d = new state.Token("old", "", 0);
      d.content = m[0];
      setMeta<OldMeta>(d, { text: m[0], message: msg.date(field, value) });
      out.push(d);
      last = m.index + m[0].length;
    }
    if (last < c.content.length) out.push(textToken(state, c.content.slice(last)));
  }
  return out;
}

const dateNames = new Set(["due", "start", "done", "time"]);

/** Drops the spaces before a task's date chips, which have a margin of their own. */
function tidyDates(children: Token[]): Token[] {
  const out: Token[] = [];
  for (const c of children) {
    const date = c.type === "call" && dateNames.has(meta<CallMeta>(c).call.name) && !meta<CallMeta>(c).call.err;
    const prev = out[out.length - 1];
    if (date && prev?.type === "text") {
      prev.content = prev.content.trimEnd();
      if (!prev.content) out.pop();
    }
    out.push(c);
  }
  return out;
}

function textToken(state: StateCore, content: string): Token {
  const t = new state.Token("text", "", 0);
  t.content = content;
  return t;
}

/** The text a run of inline tokens shows, for heading ids and the outline. */
export function plainText(children: Token[]): string {
  let s = "";
  for (const c of children) {
    if (c.type === "text" || c.type === "code_inline") s += c.content;
    else if (c.type === "call") s += callText(meta<CallMeta>(c).call);
    else if (c.type === "old") s += c.content;
    else if (c.type === "softbreak" || c.type === "hardbreak") s += " ";
    else if (c.children) s += plainText(c.children);
  }
  return s;
}

/** What an inline call reads as in plain text. */
function callText(c: Call): string {
  if (c.err) return c.body;
  if (c.name === "link" || c.name === "embed" || c.name === "demo") {
    const t = target(c.body);
    return t.text || t.path || t.fragment;
  }
  return c.body;
}

/** A block rule that, asked whether a line ends the block before it, measures the line where
 * CommonMark has it. A line an outer quote found lazy, which markdown-it marks with an indent of
 * -1, goes on with the paragraph: the quote has tried the same rules on its real indent. A line
 * left of a list item's text is indented from the list's own margin, as the list rule has it. */
function asTerminator(rule: BlockRule): BlockRule {
  return (state, startLine, endLine, silent) => {
    if (silent) {
      const n = state.sCount[startLine];
      if (n < 0 || (state.listIndent >= 0 && n < state.blkIndent && n - state.listIndent >= 4)) return false;
    }
    return rule(state, startLine, endLine, silent);
  };
}

/** markdown-it's list rule, counting the lists the parser is in. */
function counted(rule: BlockRule): BlockRule {
  return (state, startLine, endLine, silent) => {
    if (silent) return rule(state, startLine, endLine, silent);
    const env = state.env as ParseEnv;
    env.lists = (env.lists ?? 0) + 1;
    try {
      return rule(state, startLine, endLine, silent);
    } finally {
      env.lists--;
    }
  };
}

/** markdown-it's table rule, taking only the tables GitHub takes. A line that starts a list,
 * heading or other block is not a header row, though markdown-it tries tables first. A table
 * that ends a paragraph is made where the paragraph ended, if no other block ends it there and
 * its header row is not a lazy line, which goes on with the paragraph. */
function gfmTable(md: MarkdownIt, rule: BlockRule): BlockRule {
  const named = (names: string[]) => md.block.ruler.__rules__.filter((r) => names.includes(r.name)).map((r) => r.fn as BlockRule);
  const starts = named(["fence", "blockquote", "hr", "list", "heading", "container", "stray_close", "old_math_block"]);
  const self: BlockRule = (state, startLine, endLine, silent) => {
    const env = state.env as ParseEnv;
    if (silent && state.parentType === "paragraph") {
      if (state.sCount[startLine] < state.blkIndent) return false;
      const others = md.block.ruler.getRules("paragraph").filter((r) => r !== self) as BlockRule[];
      if (others.some((r) => r(state, startLine, endLine, true)) || !rule(state, startLine, endLine, true)) return false;
      env.tableAt = startLine;
      return true;
    }
    if (env.tableAt !== startLine) {
      const parent = state.parentType;
      state.parentType = "root" as typeof state.parentType;
      const other = starts.some((r) => r(state, startLine, endLine, true));
      state.parentType = parent;
      if (other) return false;
    }
    if (silent) return rule(state, startLine, endLine, true);
    env.tableAt = undefined;
    return rule(state, startLine, endLine, false);
  };
  return self;
}

const schemeChar = /[A-Za-z0-9+.-]/;

/** markdown-it's linkify rule, finding a bare link only where goldmark looks for one: at the start
 * of a line or after a space, *, _, ~ or (. A link elsewhere would hide what is in it. */
function linkify(rule: InlineRule): InlineRule {
  return (state, silent) => {
    const min = state.pos - Math.min(10, state.pending.length, state.pos);
    let p = state.pos;
    while (p > min && schemeChar.test(state.src[p - 1])) p--;
    if (p > 0 && !" \t\n*_~(".includes(state.src[p - 1])) return false;
    return rule(state, silent);
  };
}

export function syntax(md: MarkdownIt): void {
  // Bare links need a scheme, as in http://example.com.
  md.linkify.set({ fuzzyLink: false, fuzzyEmail: false });
  const lk = md.inline.ruler.__rules__.find((r) => r.name === "linkify")!;
  md.inline.ruler.at("linkify", linkify(lk.fn));
  // Reference links are not read: links are [text](url).
  md.disable("reference");
  md.block.ruler.before("table", "front_matter", frontMatter);
  md.block.ruler.before("fence", "container", container, { alt: ["paragraph", "reference", "blockquote", "list"] });
  md.block.ruler.before("fence", "stray_close", strayClose, { alt: ["paragraph", "reference", "blockquote", "list"] });
  md.block.ruler.before("fence", "old_math_block", oldMathBlock, { alt: ["paragraph", "reference", "blockquote", "list"] });
  md.inline.ruler.before("backticks", "call", callRule);
  md.inline.ruler.before("link", "old_link", oldLink);
  md.inline.ruler.after("escape", "old_math", oldMath);
  md.inline.ruler.before("html_inline", "line_break", lineBreak);
  md.inline.ruler.at("image", image(md.inline.ruler.__rules__.find((r) => r.name === "image")!.fn));
  for (const r of md.block.ruler.__rules__) {
    if (r.alt.length) md.block.ruler.at(r.name, asTerminator(r.fn), { alt: r.alt });
  }
  const list = md.block.ruler.__rules__.find((r) => r.name === "list")!;
  md.block.ruler.at("list", counted(list.fn), { alt: list.alt });
  const table = md.block.ruler.__rules__.find((r) => r.name === "table")!;
  md.block.ruler.at("table", gfmTable(md, table.fn), { alt: table.alt });
  md.core.ruler.after("block", "syntax_blocks", blocks);
  md.core.ruler.after("inline", "syntax_inlines", inlines);
  md.core.ruler.after("syntax_inlines", "syntax_courses", courses);
}
