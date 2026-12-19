// The markdown-it plugin for Obsidian syntax (PLAN.md section 10):
//
//   [[target#heading|alias]]   wikilinks       -> "wikilink" tokens
//   ![[target#page=3|400]]     embeds          -> "wikilink" tokens, meta.embed
//   $x$, $$x$$                 LaTeX           -> "math_inline", "math_display"
//   > [!note]- Title           callouts        -> "callout_open", "callout_close"
//   - [x] Task 📅 2026-11-04   tasks, dates    -> meta.task, "task_date"
//   --- front matter ---       kept out of the page
//   <br>                       a line break, other raw HTML stays text
//
// It only makes tokens. render.tsx builds React elements from them, never an HTML string.

import type { Env, MarkdownIt, StateBlock, StateCore, StateInline, Token } from "markdown-it";
import { parseLinkInner } from "../lib/links.ts";
import { slugify } from "../lib/paths.ts";

export interface WikiLink {
  target: string;   // as written, without #fragment and |alias
  fragment: string; // heading, ^block or page=N
  alias: string;    // display text for a link, a width or alt text for an embed
  embed: boolean;
}

export interface TaskInfo {
  char: string;     // the character between the brackets
  checked: boolean;
  line: number;     // the source line of the task, counted from 0
}

export interface CalloutInfo {
  kind: string;     // note, tip, warning, …
  fold: "" | "+" | "-";
  title: string;
}

export interface Heading {
  level: number;
  text: string;
  id: string;
}

/** A token's meta, typed by the rule that set it. */
export function meta<T>(t: Token): T {
  return t.meta as unknown as T;
}

export function attr(t: Token, name: string): string {
  const v = t.attrGet(name);
  return v === null ? "" : String(v);
}

export interface ParseEnv extends Env {
  headings?: Heading[];
  frontMatter?: string;
}

const SPACE = (c: number) => c === 0x20 || c === 0x09 || c === 0x0a || c === 0x0d;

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

/** Display math: $$ on a line of its own (or $$…$$ alone on one line). */
function mathBlock(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4) return false;
  let pos = state.bMarks[startLine] + state.tShift[startLine];
  let max = state.eMarks[startLine];
  if (!state.src.startsWith("$$", pos)) return false;
  const first = state.src.slice(pos + 2, max).trim();
  const lines: string[] = [];
  let next = startLine;
  let closed = false;
  if (first.endsWith("$$")) {
    if (first.length < 3) return false; // "$$$$" or "$$ $$"
    lines.push(first.slice(0, -2));
    closed = true;
  } else {
    if (first.includes("$$")) return false; // $$a$$ followed by text: inline display math
    if (first) lines.push(first);
    for (next = startLine + 1; next < endLine; next++) {
      pos = state.bMarks[next] + state.tShift[next];
      max = state.eMarks[next];
      if (pos < max && state.sCount[next] < state.blkIndent) break;
      const line = state.src.slice(pos, max).trimEnd();
      if (line.endsWith("$$")) {
        lines.push(line.slice(0, -2));
        closed = true;
        break;
      }
      lines.push(line);
    }
  }
  if (!closed) return false;
  if (silent) return true;
  state.line = next + 1;
  const token = state.push("math_display", "div", 0);
  token.block = true;
  token.content = lines.join("\n").trim();
  token.markup = "$$";
  token.map = [startLine, state.line];
  return true;
}

function wikilink(state: StateInline, silent: boolean): boolean {
  const src = state.src;
  let pos = state.pos;
  let embed = false;
  if (src.charCodeAt(pos) === 0x21 /* ! */) {
    embed = true;
    pos++;
  }
  if (!src.startsWith("[[", pos)) return false;
  const start = pos + 2;
  const end = src.indexOf("]]", start);
  if (end < 0 || end + 2 > state.posMax) return false;
  const inner = src.slice(start, end);
  if (!inner.trim() || /[[\]\n]/.test(inner)) return false;
  const { target, fragment, alias } = parseLinkInner(inner);
  if (!target && (embed || !fragment)) return false; // ![[#x]] and [[|x]] stay text
  if (!silent) {
    const token = state.push("wikilink", embed ? "img" : "a", 0);
    token.markup = src.slice(state.pos, end + 2);
    token.meta = { target, fragment, alias, embed } satisfies WikiLink;
  }
  state.pos = end + 2;
  return true;
}

/** $inline$ and $$display$$ math inside a paragraph. */
function mathInline(state: StateInline, silent: boolean): boolean {
  const src = state.src;
  const pos = state.pos;
  if (src.charCodeAt(pos) !== 0x24 /* $ */) return false;
  if (src.charCodeAt(pos + 1) === 0x24) {
    const end = src.indexOf("$$", pos + 2);
    if (end < 0 || end + 2 > state.posMax) return false;
    const content = src.slice(pos + 2, end);
    if (!content.trim()) return false;
    if (!silent) {
      const token = state.push("math_inline_display", "span", 0);
      token.content = content.trim();
      token.markup = "$$";
    }
    state.pos = end + 2;
    return true;
  }
  // Pandoc's rule, as in Obsidian: no space after the opening $, none before the closing $
  // and no digit after it. So "$5 and $10" stays text.
  if (pos + 1 >= state.posMax || SPACE(src.charCodeAt(pos + 1))) return false;
  let i = pos + 1;
  for (; i < state.posMax; i++) {
    const c = src.charCodeAt(i);
    if (c === 0x5c /* \ */) {
      i++;
      continue;
    }
    if (c === 0x24) {
      const after = src.charCodeAt(i + 1);
      if (!SPACE(src.charCodeAt(i - 1)) && !(after >= 0x30 && after <= 0x39)) break;
    }
  }
  if (i >= state.posMax) return false;
  if (!silent) {
    const token = state.push("math_inline", "span", 0);
    token.content = src.slice(pos + 1, i);
    token.markup = "$";
  }
  state.pos = i + 1;
  return true;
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

const calloutHead = /^\[!([^\]\s]+)\]([+-]?)[ \t]*(.*)$/;
const taskHead = /^\[([^\]])\](?:[ \t]+|$)/;

/** After block parsing: turns blockquotes into callouts and list items into tasks. */
function blocks(state: StateCore): void {
  const tokens = state.tokens;
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type === "blockquote_open") callout(state, i);
    else if (t.type === "list_item_open") task(tokens, i);
  }
}

function callout(state: StateCore, i: number): void {
  const tokens = state.tokens;
  const open = tokens[i];
  const para = tokens[i + 1];
  const inline = tokens[i + 2];
  if (para?.type !== "paragraph_open" || inline?.type !== "inline") return;
  const nl = inline.content.indexOf("\n");
  const first = nl < 0 ? inline.content : inline.content.slice(0, nl);
  const m = calloutHead.exec(first.trim());
  if (!m) return;

  let depth = 0;
  for (let j = i + 1; j < tokens.length; j++) {
    if (tokens[j].type === "blockquote_open") depth++;
    if (tokens[j].type === "blockquote_close") {
      if (depth === 0) {
        tokens[j].type = "callout_close";
        tokens[j].tag = "div";
        break;
      }
      depth--;
    }
  }
  const kind = m[1].toLowerCase();
  const title = m[3].trim() || kind.charAt(0).toUpperCase() + kind.slice(1);
  open.type = "callout_open";
  open.tag = "div";
  open.meta = { kind, fold: m[2] as CalloutInfo["fold"], title } satisfies CalloutInfo;

  const rest = nl < 0 ? "" : inline.content.slice(nl + 1);
  if (rest.trim()) inline.content = rest;
  else tokens.splice(i + 1, 3); // the paragraph held only the head

  // The title gets its own inline token, so it may hold math or links.
  const titleOpen = new state.Token("callout_title_open", "div", 1);
  const titleInline = new state.Token("inline", "", 0);
  titleInline.content = title;
  titleInline.children = [];
  titleInline.map = open.map;
  const titleClose = new state.Token("callout_title_close", "div", -1);
  tokens.splice(i + 1, 0, titleOpen, titleInline, titleClose);
}

function task(tokens: Token[], i: number): void {
  const item = tokens[i];
  const para = tokens[i + 1];
  const inline = tokens[i + 2];
  if (para?.type !== "paragraph_open" || inline?.type !== "inline" || !item.map) return;
  const m = taskHead.exec(inline.content);
  if (!m) return;
  inline.content = inline.content.slice(m[0].length);
  item.meta = { ...(item.meta ?? {}), task: { char: m[1], checked: m[1] !== " ", line: item.map[0] } satisfies TaskInfo };
}

const taskDate = /[ \t]*(📅|✅)\uFE0F?[ \t]*(\d{4}-\d{2}-\d{2})/gu;

/** After inline parsing: dates on task lines, and heading ids for the outline. */
function inlines(state: StateCore): void {
  const tokens = state.tokens;
  const env = state.env as ParseEnv;
  const headings: Heading[] = (env.headings = []);
  const used = new Map<string, number>();
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type === "list_item_open" && t.meta?.task && tokens[i + 2]?.children) {
      tokens[i + 2].children = splitDates(state, tokens[i + 2].children!);
    } else if (t.type === "heading_open" && tokens[i + 1]?.type === "inline") {
      const text = plainText(tokens[i + 1].children ?? []).trim();
      let id = slugify(text);
      const n = used.get(id) ?? 0;
      used.set(id, n + 1);
      if (n) id += "-" + n;
      t.attrSet("id", id);
      headings.push({ level: Number(t.tag.slice(1)), text, id });
    }
  }
}

function splitDates(state: StateCore, children: Token[]): Token[] {
  const out: Token[] = [];
  for (const c of children) {
    if (c.type !== "text" || !/📅|✅/u.test(c.content)) {
      out.push(c);
      continue;
    }
    let last = 0;
    for (const m of c.content.matchAll(taskDate)) {
      if (m.index > last) out.push(textToken(state, c.content.slice(last, m.index)));
      const d = new state.Token("task_date", "span", 0);
      d.meta = { kind: m[1] === "📅" ? "due" : "done", date: m[2] };
      d.content = m[0].trim();
      out.push(d);
      last = m.index + m[0].length;
    }
    if (last < c.content.length) out.push(textToken(state, c.content.slice(last)));
  }
  return out;
}

function textToken(state: StateCore, content: string): Token {
  const t = new state.Token("text", "", 0);
  t.content = content;
  return t;
}

/** The text a run of inline tokens shows, for heading ids and the outline. */
function plainText(children: Token[]): string {
  let s = "";
  for (const c of children) {
    if (c.type === "text" || c.type === "code_inline") s += c.content;
    else if (c.type === "math_inline" || c.type === "math_inline_display") s += c.content;
    else if (c.type === "wikilink") {
      const l = meta<WikiLink>(c);
      s += l.alias || l.target || l.fragment;
    } else if (c.type === "softbreak" || c.type === "hardbreak") s += " ";
    else if (c.children) s += plainText(c.children);
  }
  return s;
}

export function obsidian(md: MarkdownIt): void {
  md.block.ruler.before("table", "front_matter", frontMatter);
  md.block.ruler.before("fence", "math_display", mathBlock, { alt: ["paragraph", "reference", "blockquote", "list"] });
  md.inline.ruler.before("link", "wikilink", wikilink);
  md.inline.ruler.after("escape", "math_inline", mathInline);
  md.inline.ruler.before("html_inline", "line_break", lineBreak);
  md.core.ruler.after("block", "obsidian_blocks", blocks);
  md.core.ruler.after("inline", "obsidian_inlines", inlines);
}
