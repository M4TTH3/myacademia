// How much of a note is drawn in full. A note could embed thousands of notes or hold
// thousands of schedule lists, so past a budget an embed is a link.

import type { Token } from "markdown-it";
import type { LinkIndex } from "../lib/links.ts";
import { decodePath, kindOf } from "../lib/paths.ts";
import { target } from "./plugins.ts";
import { attr, meta, type CallMeta } from "./syntax.ts";

/** How many note embeds, and how many schedule lists, a note draws in full. */
export const maxShown = 20;

/** How many demos a note runs at once. */
export const maxDemos = 8;

/** Whether href leaves the vault, for the web or mail. */
export const external = (href: string) => /^[a-z][a-z0-9+.-]*:/i.test(href);

/** A markdown link's path: next to the note first, then by name like a link call. */
export function resolveRelative(href: string, links: LinkIndex, notePath: string): { path: string; fragment: string } {
  const hash = href.indexOf("#");
  const fragment = hash < 0 ? "" : decodePath(href.slice(hash + 1));
  const to = decodePath(hash < 0 ? href : href.slice(0, hash));
  if (!to) return { path: "", fragment };
  const rel = to.startsWith("./") || to.startsWith("../") ? to : "./" + to;
  return { path: links.resolve(rel, notePath) || links.resolve(to, notePath), fragment };
}

/** Whether t embeds a note, by an embed call or a markdown image. */
function embedsNote(t: Token, links: LinkIndex, notePath: string): boolean {
  if (t.type === "call") {
    const { call } = meta<CallMeta>(t);
    return !call.err && call.name === "embed" && kindOf(links.resolve(target(call.body).path, notePath)) === "markdown";
  }
  if (t.type !== "image") return false;
  const src = attr(t, "src");
  return !external(src) && kindOf(resolveRelative(src, links, notePath).path) === "markdown";
}

/** The tokens drawn in full: the first maxShown note embeds and schedule lists, and maxDemos demos. */
export function shownIn(tokens: Token[], links: LinkIndex, notePath: string): Set<Token> {
  const shown = new Set<Token>();
  let notes = 0;
  let lists = 0;
  let demos = 0;
  const visit = (t: Token) => {
    if (t.type === "call_fence" && meta<CallMeta>(t).call.name === "schedule" && meta<CallMeta>(t).call.command === "list") {
      if (lists++ < maxShown) shown.add(t);
    } else if (t.type === "call" && meta<CallMeta>(t).call.name === "demo") {
      if (demos++ < maxDemos) shown.add(t);
    } else if (notes < maxShown && embedsNote(t, links, notePath)) {
      notes++;
      shown.add(t);
    }
    t.children?.forEach(visit);
  };
  tokens.forEach(visit);
  return shown;
}
