// The workspace store wired to the server and the vault's events, and the hooks views use to keep
// their place in a file.

import { useCallback, useContext, useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { PaneContext, ScrollRoot } from "../app/context.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, ApiError, why } from "./api.ts";
import { moveDrafts } from "./drafts.ts";
import { onVaultEvent } from "./events.ts";
import { decodePath, fileUrl } from "./paths.ts";
import { navigate } from "./router.ts";
import { reloadSessions, sessionUrl } from "./sessions.ts";
import { lineNow, linesAt, onWidth, viewTop } from "./view.ts";
import { beside, Gone, MAX_TABS, normalize, Stale, WorkspaceStore, type Pane, type Place, type Snapshot, type Spot, type State } from "./workspace.ts";

function snapshot(b: Record<string, unknown>): Snapshot {
  const s: Snapshot = { session: String(b.session ?? ""), version: Number(b.version) || 0, workspace: normalize(b.workspace) };
  if (typeof b.left === "string" && b.left) s.left = b.left;
  return s;
}

export const workspace = new WorkspaceStore({
  get: async () => snapshot(await api.workspace()),
  put: async (session, base, ws, keepalive) => {
    try {
      return (await api.saveWorkspace(session, base, ws, keepalive)).version;
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) throw new Stale(snapshot(e.body));
      // Gone, or refused: retrying would never help.
      if (e instanceof ApiError && [400, 404, 413].includes(e.status)) throw new Gone();
      throw e;
    }
  },
  enter: async (session) => snapshot(await api.enterWorkspace(session)),
});

const SESSIONS = "Sessions/";

// Registered first, so the workspace and drafts have followed a move before any view reacts to it.
onVaultEvent((e) => {
  if (e.type === "reconnect") return void refresh();
  const c = e.change;
  if (c.op === "move" && c.to) {
    workspace.follow(c.path, c.to);
    moveDrafts(c.path, c.to);
  }
  // The session in use went away: the server says where to go.
  const s = workspace.get().session;
  const folder = SESSIONS + s;
  if (s && (c.op === "delete" || c.op === "move") && (c.path === folder || folder.startsWith(c.path + "/"))) void refresh();
});

let lastRefresh = 0;
function refresh() {
  lastRefresh = Date.now();
  return workspace.refresh().catch(() => {});
}

/** Where a workspace switch lands: its main file, else the session's page or home. */
function goTo(s: Pick<Snapshot, "session" | "workspace">) {
  const m = s.workspace.main;
  navigate(m ? fileUrl(m.path) : s.session ? sessionUrl(s.session) : "/");
}

/** Records each pane's place now, for a page about to close. */
const unrecorded = new Set<() => void>();

/** Loads the workspace, then keeps it in step with other windows and saves it as the page closes. */
export function useWorkspaceSync() {
  useEffect(() => {
    workspace.onSwitch = (s) => {
      toast(s.left ? `The session "${s.left}" no longer exists, so your usual tabs are back.`
        : s.session ? `Now in the session "${s.session}", entered in another window.`
        : "Back in your usual tabs, left in another window.");
      goTo(s);
    };
    void refresh();
    const onHide = () => {
      for (const fn of unrecorded) fn();
      workspace.flushOnClose();
    };
    const onVisible = () => {
      if (document.visibilityState === "hidden") onHide();
      else if (Date.now() - lastRefresh > 2000) void refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("pagehide", onHide);
    return () => {
      workspace.onSwitch = () => {};
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("pagehide", onHide);
    };
  }, []);
}

/** A part of the workspace. sel must return a value that only changes when the part does. */
export function useWs<T>(sel: (s: State) => T): T {
  return useSyncExternalStore(workspace.subscribe, () => sel(workspace.get()));
}

/** A session's tabs and panes as they were left, without entering it. */
export const leftIn = async (id: string) => snapshot(await api.workspace(id)).workspace;

/** Enters a session's workspace, or the usual one for "", and goes to where it was left, or to a place
 * in one of its files: a heading's id, or "" for the top. */
export async function enterSession(id: string, to?: { path: string; hash: string }) {
  try {
    if (!id || workspace.get().session !== id) {
      await workspace.enter(id);
      reloadSessions(); // entering records edits in the session, leaving stops
    }
    const s = workspace.get();
    if (!to) return goTo(s);
    const side = beside(s.workspace, to.path);
    if (side !== s.workspace.side) workspace.do({ op: "show", pane: "side", place: side });
    if (!to.hash) workspace.do({ op: "spot", pane: "main", path: to.path, spot: {} });
    navigate(fileUrl(to.path, to.hash));
  } catch (e) {
    toast(e instanceof ApiError && e.status === 404 ? "That session no longer exists." : why(e));
  }
}

/** path's tab, with its place, or path at the top. */
export function placeFor(path: string): Place {
  const tab = workspace.get().workspace.tabs.find((t) => t.path === path);
  return tab ? { ...tab } : { path };
}

/** Shows path in a pane, at its tab's place. */
export function openIn(pane: Pane, path: string) {
  if (pane === "main") navigate(fileUrl(path));
  else if (workspace.get().workspace.side?.path !== path) workspace.do({ op: "show", pane, place: placeFor(path) });
}

/** The main pane shows path: it takes the place of the file's tab. Called as the address changes. */
export function showMain(path: string) {
  const ws = workspace.get().workspace;
  if (!path || ws.main?.path === path) return;
  workspace.do({ op: "show", pane: "main", place: placeFor(path) });
}

export const closeSide = () => workspace.do({ op: "show", pane: "side", place: null });

/** Opens the next tab, or the previous for -1, in pane. here is what the pane shows. */
export function stepTab(pane: Pane, here: string | null, dir: 1 | -1) {
  const tabs = workspace.get().workspace.tabs;
  if (!tabs.length) return;
  const i = tabs.findIndex((t) => t.path === here);
  const next = i < 0 ? (dir > 0 ? 0 : tabs.length - 1) : (i + dir + tabs.length) % tabs.length;
  openIn(pane, tabs[next].path);
}

export const pinned = (path: string) => workspace.get().workspace.tabs.some((t) => t.path === path);

/** Keeps path as a tab at where pane is in it, or closes its tab. */
export function togglePin(pane: Pane, path: string) {
  if (!path) return;
  if (pinned(path)) return workspace.do({ op: "unpin", path });
  const ws = workspace.get().workspace;
  if (ws.tabs.length >= MAX_TABS) return toast(`You can keep up to ${MAX_TABS} tabs. Close one first.`);
  const here = ws[pane];
  workspace.do({ op: "pin", place: here?.path === path ? { ...here } : { path } });
}

/** Navigation that stays in the side pane when it starts there. */
export function usePaneNavigate() {
  const pane = useContext(PaneContext);
  return useCallback((url: string, opts?: { replace?: boolean }) => {
    const path = url.startsWith("/files/") ? decodePath(url.slice(7).split("#")[0]).replace(/\/+$/, "") : "";
    if (pane === "side" && path) openIn("side", path);
    else navigate(url, opts);
  }, [pane]);
}

/** Records where a pane is in path. Spots from before the workspace loads would undo its saved ones. */
export function recordSpot(pane: Pane, path: string, spot: Spot) {
  if (returning?.pane === pane && returning.path === path) returning = null;
  if (workspace.get().loaded) workspace.do({ op: "spot", pane, path, spot });
}

/** A spot to the pixel: off is how far past the top of its line or page the view starts. Only kept here. */
export interface Exact extends Spot {
  off?: number;
  text?: string[]; // what a note says there, to find it again once lines were added above
}

/** Panes with an open editor, which nothing but the reader may close. */
export const editingIn = new Set<Pane>();

interface Reader {
  path: string;
  read: () => Exact | null;
  lines: () => Lines | null;
}

/** The lines in view, from line to to. */
export interface Lines {
  line: number;
  to: number;
}

const readers = new Map<Pane, Reader>();
let onReaders = () => {};
/** Calls fn when a pane's page is ready to say where the reader is. */
export const watchReaders = (fn: () => void) => void (onReaders = fn);
let returning: { pane: Pane; path: string; spot: Exact } | null = null;

/** Lets a page of its own kind, such as a PDF, say where the reader is in path. */
export function readFrom(pane: Pane, path: string, read: () => Exact | null): () => void {
  const mine: Reader = { path, read, lines: () => null };
  readers.set(pane, mine);
  return () => {
    if (readers.get(pane) === mine) readers.delete(pane);
  };
}

/** Where the reader is in path now. */
export function spotNow(pane: Pane, path: string): Exact {
  const r = readers.get(pane);
  return (r?.path === path ? r.read() : savedSpot(pane, path)) ?? {};
}

/** The lines of path in view in pane, or null for a file without lines. */
export function linesInView(pane: Pane, path: string): Lines | null {
  const r = readers.get(pane);
  return r?.path === path ? r.lines() : null;
}

// The page of the PDF in each pane. The workspace is shared by all windows, so it may tell another's.
const pages = new Map<Pane, { path: string; page: number }>();
const pageWatchers = new Set<() => void>();

export function setPage(pane: Pane, path: string, page: number) {
  pages.set(pane, { path, page });
  for (const fn of pageWatchers) fn();
  onReaders();
}

/** The page of path that pane shows, for a PDF. */
export function pageNow(pane: Pane, path: string): number | undefined {
  const p = pages.get(pane);
  return p?.path === path ? p.page : savedSpot(pane, path)?.page;
}

export const usePageNow = (pane: Pane, path: string | null) => useSyncExternalStore((fn) => {
  pageWatchers.add(fn);
  return () => void pageWatchers.delete(fn);
}, () => (path === null ? undefined : pageNow(pane, path)));

/** Makes pane open path at spot, exactly, the next time it opens it. */
export function returnTo(pane: Pane, path: string, spot: Exact) {
  for (const fn of unrecorded) fn(); // or a late record would undo it
  returning = { pane, path, spot };
  workspace.do({ op: "show", pane, place: { path, ...spot } });
}

/** Where a pane last was in path: its own place if it shows path, else the file's tab. */
export function savedSpot(pane: Pane, path: string): Exact | null {
  if (returning?.pane === pane && returning.path === path) return returning.spot;
  const ws = workspace.get().workspace;
  const own = ws[pane];
  if (own && own.path === path) return own;
  return ws.tabs.find((t) => t.path === path) ?? null;
}

/** Finds spots on the screen: y is a height in client coordinates. */
export interface Locator {
  at(y: number): Exact | null;
  /** Where s is on the screen, or null if it is not there yet. */
  top(s: Exact): number | null;
}

const shown = (r: DOMRect) => r.width > 0 || r.height > 0;

/** A rendered note, whose blocks carry data-line. Their tops grow in document order, but for the
 * steps that are not shown. lines gives its source. */
export function noteLocator(content: HTMLElement, lines: () => string[]): Locator {
  const blocks = () => content.querySelectorAll<HTMLElement>("[data-line]:not(.step.is-off *)");
  return {
    at(y) {
      let line = 0;
      for (const el of blocks()) {
        const r = el.getBoundingClientRect();
        if (!shown(r)) continue;
        if (r.top > y + 2) break;
        line = Number(el.dataset.line) || line;
      }
      return line ? { line, text: linesAt(lines(), line) } : null;
    },
    top(s) {
      if (!s.line) return null;
      const line = s.text ? lineNow(lines(), s.line, s.text) : s.line;
      let best: number | null = null;
      for (const el of blocks()) {
        if (Number(el.dataset.line) > line) break;
        const r = el.getBoundingClientRect();
        if (shown(r)) best = r.top;
      }
      return best;
    },
  };
}

/** The editor, by its own lines. */
export function editorLocator(ed: { lineAt(y: number): number; lineTop(n: number): number }): Locator {
  return {
    at: (y) => ({ line: ed.lineAt(y) }),
    top: (s) => (s.line ? ed.lineTop(s.line) : null),
  };
}

/** Anything else: how far down it is scrolled. */
export const byFraction = "fraction";

function read(scroller: HTMLElement, loc: Locator | typeof byFraction): Exact | null {
  if (scroller.scrollTop < 4) return {}; // the top
  if (loc === byFraction) {
    const room = scroller.scrollHeight - scroller.clientHeight;
    return room > 0 ? { frac: Math.min(1, Math.round((scroller.scrollTop / room) * 1e4) / 1e4) } : {};
  }
  const y = viewTop(scroller);
  const s = loc.at(y);
  const top = s && loc.top(s);
  return s && typeof top === "number" ? { ...s, off: y - top } : s;
}

/** Goes to s and keeps it in place while late content (images, slides, maths) grows above it. */
export function restore(scroller: HTMLElement, loc: Locator | typeof byFraction, s: Exact): () => void {
  const go = () => {
    if (loc === byFraction) {
      if (s.frac) scroller.scrollTop = s.frac * Math.max(0, scroller.scrollHeight - scroller.clientHeight);
      return;
    }
    const y = loc.top(s);
    if (y !== null) scroller.scrollTop += y + (s.off ?? 0) - viewTop(scroller);
  };
  go();
  const ro = new ResizeObserver(go);
  for (const c of scroller.children) ro.observe(c);
  // The reader taking over ends it, and so does time.
  const off = onReader(scroller, () => stop());
  const timer = setTimeout(() => stop(), 4000);
  const stop = () => {
    ro.disconnect();
    clearTimeout(timer);
    off();
  };
  return stop;
}

/** Opens the folded blocks el is in, and the step. */
export function reveal(el: Element) {
  for (let d = el.closest("details"); d; d = d.parentElement?.closest("details") ?? null) d.open = true;
  for (let s = el.closest(".step"); s; s = s.parentElement?.closest(".step") ?? null) {
    document.getElementById(s.getAttribute("aria-labelledby")!)?.click();
  }
}

/** Goes to a source line in a rendered note, opening what is folded over it, and marks its block for a moment. */
export function showLine(scroller: HTMLElement, content: HTMLElement, loc: Locator, line: number): () => void {
  let block: HTMLElement | undefined;
  for (const el of content.querySelectorAll<HTMLElement>("[data-line]")) {
    if (Number(el.dataset.line) > line) break;
    block = el;
  }
  if (block) reveal(block);
  // A line in a step is shown with the picture over it.
  for (let s = block?.closest<HTMLElement>(".steps"); s; s = s.parentElement?.closest<HTMLElement>(".steps")) line = Number(s.dataset.line);
  block?.classList.add("is-found");
  const above = 16; // a little space over it
  const top = (at: Exact) => {
    const y = loc.top(at);
    return y === null ? null : y - above;
  };
  const stop = restore(scroller, { ...loc, top }, { line });
  return () => {
    block?.classList.remove("is-found");
    stop();
  };
}

/** Calls fn when the reader scrolls, touches, clicks or types, and returns how to stop. */
function onReader(scroller: HTMLElement, fn: () => void) {
  const events = ["wheel", "touchstart", "pointerdown"];
  for (const ev of events) scroller.addEventListener(ev, fn, { passive: true });
  window.addEventListener("keydown", fn);
  return () => {
    for (const ev of events) scroller.removeEventListener(ev, fn);
    window.removeEventListener("keydown", fn);
  };
}

/**
 * Keeps this pane's place in path: goes back to the saved spot once loc is ready, unless the address
 * names a spot of its own, then records where the reader is as they scroll. When text changes, the same
 * lines stay in view.
 */
export function usePlace(path: string, loc: Locator | typeof byFraction | null, ownSpot = false, text = "") {
  const scroller = useContext(ScrollRoot);
  const pane = useContext(PaneContext);
  const loaded = useWs((s) => s.loaded);
  // Only the reader's own scrolling is a place: not the offset left by the view before (as with Edit
  // and Done), and not a restore cut short at the end of the page. A link to a spot is the reader's.
  const acted = useRef(false);

  useLayoutEffect(() => {
    acted.current = ownSpot;
    if (!scroller) return;
    return onReader(scroller, () => void (acted.current = true));
  }, [scroller, pane, path, ownSpot]);

  useLayoutEffect(() => {
    // A late load must not pull back a reader who has already moved.
    if (!scroller || !loc || ownSpot || !loaded || acted.current) return;
    const s = savedSpot(pane, path);
    if (s && (s.line || s.frac)) return restore(scroller, loc, s);
  }, [scroller, loc, pane, path, ownSpot, loaded]);

  useLayoutEffect(() => {
    if (!scroller || !loc) return;
    const lines = () => {
      if (loc === byFraction) return null;
      const edge = 24; // pixels, so a line that only peeks in does not count
      const line = loc.at(viewTop(scroller) + edge)?.line ?? 1;
      const to = loc.at(scroller.getBoundingClientRect().bottom - edge)?.line;
      return to ? { line, to } : null;
    };
    const mine = { path, read: () => read(scroller, loc), lines };
    readers.set(pane, mine);
    onReaders();
    return () => {
      if (readers.get(pane) === mine) readers.delete(pane);
    };
  }, [scroller, loc, pane, path]);

  const seen = useRef<Exact | null>(null);
  useLayoutEffect(() => {
    if (scroller && loc && seen.current) return restore(scroller, loc, seen.current);
  }, [text]);

  // A split opened or closed beside it, or the window resized: the same lines stay in view.
  useEffect(() => {
    if (!scroller || !loc) return;
    seen.current = read(scroller, loc);
    let width = scroller.clientWidth;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stop = () => {};
    const onScroll = () => {
      timer ??= setTimeout(() => {
        timer = undefined;
        if (scroller.clientWidth === width) seen.current = read(scroller, loc);
      }, 100);
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    const off = onWidth(scroller, () => {
      width = scroller.clientWidth;
      stop();
      if (seen.current) stop = restore(scroller, loc, seen.current);
    });
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      clearTimeout(timer);
      off();
      stop();
      seen.current = null;
    };
  }, [scroller, loc]);

  useEffect(() => {
    if (!scroller || !loc) return;
    let latest: Spot | null = null;
    let throttle: ReturnType<typeof setTimeout> | undefined;
    let save: ReturnType<typeof setTimeout> | undefined;
    const record = () => {
      if (latest) recordSpot(pane, path, latest);
      latest = null;
    };
    const onScroll = () => {
      if (throttle || !acted.current) return;
      throttle = setTimeout(() => {
        throttle = undefined;
        latest = read(scroller, loc);
        clearTimeout(save);
        save = setTimeout(record, 300);
      }, 120);
    };
    const now = () => {
      if (throttle) latest = read(scroller, loc);
      clearTimeout(throttle);
      clearTimeout(save);
      throttle = undefined;
      record();
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    unrecorded.add(now);
    // A link's jump to its spot may come before this listens.
    if (acted.current) onScroll();
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      unrecorded.delete(now);
      clearTimeout(throttle);
      clearTimeout(save);
      record();
    };
  }, [scroller, loc, pane, path]);
}
