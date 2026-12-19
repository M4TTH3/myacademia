// Wikilink resolution, ported from resolve() in internal/index/links.go. The two must agree.
// The browser resolves the links it draws from the file tree, so a note need not wait for the index.

import { baseName } from "./paths.ts";

/** path.Dir: "." when there is no folder. */
function dirOf(p: string): string {
  const i = p.lastIndexOf("/");
  return i < 0 ? "." : p.slice(0, i);
}

/** The last segment, lower-case, with a .md extension dropped. */
export function nameKey(p: string): string {
  let b = baseName(p);
  if (b.toLowerCase().endsWith(".md")) b = b.slice(0, -3);
  return b.toLowerCase();
}

/** path.Join: resolves "." and "..", keeps a leading "..". */
function joinClean(dir: string, rel: string): string {
  const out: string[] = [];
  for (const seg of (dir === "." ? rel : dir + "/" + rel).split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") {
      if (out.length && out[out.length - 1] !== "..") out.pop();
      else out.push("..");
    } else out.push(seg);
  }
  return out.join("/") || ".";
}

const utf8 = new TextEncoder();

export class LinkIndex {
  private byKey = new Map<string, string[]>();

  constructor(files: Iterable<string>) {
    for (const f of files) {
      const k = nameKey(f);
      const list = this.byKey.get(k);
      if (list) list.push(f);
      else this.byKey.set(k, [f]);
    }
  }

  /** The vault path target refers to from the note at src, or "". */
  resolve(target: string, src: string): string {
    target = target.trim();
    if (!target) return "";
    return resolve(target, src, this.byKey.get(nameKey(target)) ?? []);
  }
}

/**
 * Picks the file a target refers to from candidates (every file with its name key).
 * A target starting with ./ or ../ is relative to the note. Otherwise it matches a path that ends
 * with it, with or without .md, ignoring case. Among several, an exact vault path wins, then one in
 * the note's folder, then the shortest path.
 */
export function resolve(target: string, src: string, candidates: string[]): string {
  let t = target.toLowerCase();
  if (t.startsWith("/")) t = t.slice(1);
  if (t.startsWith("./") || t.startsWith("../")) {
    const j = joinClean(dirOf(src.toLowerCase()), t);
    if (j.startsWith("../") || j === "..") return "";
    return candidates.find((c) => {
      const lc = c.toLowerCase();
      return lc === j || lc === j + ".md";
    }) ?? "";
  }

  let best = "";
  let bestRank: number[] = [];
  const srcDir = dirOf(src.toLowerCase());
  for (const c of candidates) {
    const lc = c.toLowerCase();
    const exact = lc === t || lc === t + ".md";
    if (!exact && !lc.endsWith("/" + t) && !lc.endsWith("/" + t + ".md")) continue;
    // Go's len() counts bytes.
    const rank = [exact ? 0 : 1, dirOf(lc) === srcDir ? 0 : 1, (c.split("/").length - 1) * 10000 + utf8.encode(c).length];
    const d = compare(rank, bestRank);
    if (best === "" || d < 0 || (d === 0 && c < best)) {
      best = c;
      bestRank = rank;
    }
  }
  return best;
}

function compare(a: number[], b: number[]): number {
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return a[i] - b[i];
  return 0;
}

/** Splits the inside of [[...]]: "target#fragment|alias". */
export function parseLinkInner(inner: string): { target: string; fragment: string; alias: string } {
  const bar = inner.indexOf("|");
  let target = bar < 0 ? inner : inner.slice(0, bar);
  const alias = bar < 0 ? "" : inner.slice(bar + 1).trim();
  if (target.endsWith("\\")) target = target.slice(0, -1); // [[a\|b]] inside a table
  const hash = target.indexOf("#");
  const fragment = hash < 0 ? "" : target.slice(hash + 1).trim();
  if (hash >= 0) target = target.slice(0, hash);
  return { target: target.trim(), fragment, alias };
}
