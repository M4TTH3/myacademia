import MarkdownIt from "markdown-it";
import type { Token } from "markdown-it";
import { slugify } from "../lib/paths.ts";
import { attr, obsidian, type ParseEnv } from "./obsidian.ts";

// Obsidian's defaults: a single line break is a break and bare URLs are links.
// html: false shows raw HTML as text, so nothing in a note can run.
const md = new MarkdownIt({ html: false, linkify: true, breaks: true, typographer: false });
md.use(obsidian);
// Links may point at the web, mail, or the vault.
md.validateLink = (url: string) => !/^\s*(javascript|vbscript|file|data):/i.test(url);

export interface Parsed {
  tokens: Token[];
  env: ParseEnv;
}

export function parse(src: string): Parsed {
  const env: ParseEnv = {};
  const tokens = md.parse(src, env);
  return { tokens, env };
}

/** The tokens of the first section headed fragment, or all of them. */
export function section(tokens: Token[], fragment: string): Token[] {
  if (!fragment || fragment.startsWith("^")) return tokens;
  const want = slugify(fragment);
  const start = tokens.findIndex((t) => t.type === "heading_open" && attr(t, "id") === want);
  if (start < 0) return tokens;
  const rank = (t: Token) => Number(t.tag.slice(1));
  const head = tokens[start];
  let end = start + 1;
  while (end < tokens.length && !(tokens[end].type === "heading_open" && tokens[end].level === head.level && rank(tokens[end]) <= rank(head))) end++;
  return tokens.slice(start, end);
}
