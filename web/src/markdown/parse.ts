import MarkdownIt from "markdown-it";
import type { Token } from "markdown-it";
import { slugify } from "../lib/paths.ts";
import { attr, syntax, type ParseEnv } from "./syntax.ts";

// A single line break is a break and bare URLs are links.
// html: false shows raw HTML as text, so nothing in a note can run.
const md = new MarkdownIt({ html: false, linkify: true, breaks: true, typographer: false });
md.use(syntax);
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

/** The tokens of the first section or question headed fragment, or all of them. */
export function section(tokens: Token[], fragment: string): Token[] {
  if (!fragment) return tokens;
  const want = slugify(fragment);
  const question = (t: Token) => t.type === "call_open" && attr(t, "id") !== "";
  const start = tokens.findIndex((t) => (t.type === "heading_open" || question(t)) && attr(t, "id") === want);
  if (start < 0) return tokens;
  const head = tokens[start];
  let end = start + 1;
  if (question(head)) {
    while (!(tokens[end].type === "call_close" && tokens[end].level === head.level)) end++;
    return tokens.slice(start, end + 1);
  }
  // It ends with what it is in, such as a question.
  const rank = (t: Token) => (question(t) ? 2 : t.type === "heading_open" ? Number(t.tag.slice(1)) : Infinity);
  while (end < tokens.length && tokens[end].level >= head.level && !(tokens[end].level === head.level && rank(tokens[end]) <= rank(head))) end++;
  return tokens.slice(start, end);
}
