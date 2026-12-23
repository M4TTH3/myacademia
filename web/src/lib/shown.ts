// What Claude opens in the app ("show me") and the way back: which window takes it, which pane it
// opens in and what the places are called. No DOM or React here, so it runs under node --test.

import { decodePath, displayName, encodePath, stem } from "./paths.ts";
import type { Pane, Place, Spot } from "./workspace.ts";

/** What Claude showed. */
export interface Target {
  path: string;
  page?: number;
  line?: number;
  label?: string; // such as question 2
}

/** Where a pane was, to go back to. */
export interface Stop {
  pane: Pane;
  path: string | null; // null for a page that is no file, and for a second pane that was closed
  url: string; // the main pane's address
  spot: Spot;
  panel: { path: string; page: number; at?: { page: number; off: number } } | null; // the slide panel, when it was open
  name: string;
}

export interface Notice {
  /** shown: Claude moved the pane. back: the reader went back. offer: the pane is being edited, so nothing moved. */
  kind: "shown" | "back" | "offer";
  pane: Pane;
  here: string; // what the pane shows while this stands: see hereOf
  target: Target;
  from: Stop | null;
}

/** How long a window in view waits before it takes a request, so that the one used last gets it. */
export function claimDelay(focused: boolean, idleMs: number): number {
  return focused ? 0 : 100 + Math.min(500, Math.max(0, idleMs) / 1000);
}

/** The pane to show path in: the second one, so the page being read stays. */
export function pickPane(path: string, at: {
  main: string | null; side: string | null; split: boolean; room: boolean; editing: ReadonlySet<Pane>;
}): Pane {
  if (!at.split && !at.room) return "main";
  // It is open in the first pane already, beside something else that is worth keeping.
  if (at.split && at.side !== path && at.main === path && !at.editing.has("main")) return "main";
  return "side";
}

/** What the main pane shows: its file, or the address of another page. */
export const hereOf = (file: string | null, url: string) => file ?? url;

const pages: Record<string, string> = {
  "": "the dashboard", files: "your files", sessions: "your sessions", settings: "settings", skills: "your skills", trash: "the trash",
};

/** What a reader calls a place, such as slide 25 or Lectures. */
export function nameOf(p: { path: string | null; page?: number; url?: string; label?: string }): string {
  if (p.label) return p.label;
  if (p.path) {
    if (!/\.pdf$/i.test(p.path)) return displayName(p.path);
    return `${/(^|\/)slides\//i.test(p.path) ? "slide" : "page"} ${p.page ?? 1}`;
  }
  const [, first = "", second] = (p.url ?? "").split("/");
  if (first === "sessions" && second) return "the session";
  return first === "history" ? "the history" : pages[first] ?? "the page before";
}

/** Where a workspace was left: 05 - Graphs, slide 12, beside Notes. */
export function leftAt(main: Place, side: Place | null): string {
  const pdf = /\.pdf$/i.test(main.path);
  const at = pdf ? `${stem(main.path)}, ${nameOf(main)}` : displayName(main.path);
  return at + (side ? `, beside ${stem(side.path)}` : "");
}

/** name after "You are back": on slide 25, in Lectures. */
export function backAt(from: Stop): string {
  const on = /^(slide|page) \d+$|^the (?!session$)/.test(from.name);
  return (on ? "on " : "in ") + from.name;
}

/** The notice as it reads now. A way back that only closes the second pane leads to the first one, where
 * the reader may have gone on. */
export function current(n: Notice, first: { path: string | null; page?: number; url: string }): Notice {
  const { from } = n;
  if (n.kind !== "shown" || from?.pane !== "side" || from.path || from.panel) return n;
  return { ...n, from: { ...from, name: nameOf(first) } };
}

/** The notice after a file or folder moved. */
export function followMove(n: Notice, move: (path: string) => string): Notice {
  const address = (url: string) => {
    const [, page, rest] = /^\/(sessions|history)\/(.+)$/.exec(url) ?? [];
    if (!page) return url;
    const top = page === "sessions" ? "Sessions/" : "";
    return `/${page}/${encodePath(move(top + decodePath(rest)).slice(top.length))}`;
  };
  const { from, target } = n;
  return {
    ...n,
    here: n.here.startsWith("/") ? address(n.here) : move(n.here),
    target: { ...target, path: move(target.path) },
    from: from && {
      ...from,
      path: from.path && move(from.path),
      url: address(from.url),
      name: from.path && from.name === displayName(from.path) ? displayName(move(from.path)) : from.name,
      panel: from.panel && { ...from.panel, path: move(from.panel.path) },
    },
  };
}
