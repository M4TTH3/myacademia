// "Show me" in the shell: opens what Claude asks for beside the page being read, and says so above
// it, with a button that goes back.

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Icon } from "../components/Icon.tsx";
import { useVaultEvents } from "../lib/events.ts";
import { fileUrl } from "../lib/paths.ts";
import { navigate } from "../lib/router.ts";
import { watchShows } from "../lib/show.ts";
import { backAt, current, followMove, hereOf, nameOf, pickPane, type Notice, type Stop, type Target } from "../lib/shown.ts";
import { byFraction, closeSide, editingIn, restore, pageNow, returnTo, spotNow, usePageNow } from "../lib/tabs.ts";
import { moved, type Pane } from "../lib/workspace.ts";
import { PaneContext, type SourceRef } from "./context.tsx";

const ROOM = 832; // pixels: two panes of 26rem

interface Shell {
  file: string | null;
  url: string; // the main pane's address, without its fragment
  side: string | null;
  split: boolean;
  main: HTMLElement | null;
  panel: () => SourceRef | null; // the slide panel, at the page it shows now
  setSource: (s: SourceRef | null) => void;
  openSide: (path: string, hash: string) => void;
}

interface Actions {
  notice: Notice | null;
  act: () => void;
  dismiss: () => void;
}

export const ShownContext = createContext<Actions>({ notice: null, act: () => {}, dismiss: () => {} });

const hashOf = (t: Target) => (t.page ? "page=" + t.page : t.line ? "L" + t.line : "");

/** turn grows each time the main pane must open its file anew, though the address may be the same. */
export function useShown(shell: Shell): Actions & { turn: number } {
  const [kept, setNotice] = useState<Notice | null>(null);
  const page = usePageNow("main", shell.file);
  const notice = useMemo(() => kept && current(kept, { path: shell.file, page, url: shell.url }), [kept, shell.file, page, shell.url]);
  const [turn, setTurn] = useState(0);
  const now = useRef({ shell, notice });
  now.current = { shell, notice };
  // A page that is no file has no place of its own: how far down it was, until it is open again.
  const [scroll, setScroll] = useState<{ url: string; frac: number; panel: SourceRef | null } | null>(null);

  const paneFor = (path: string): Pane => {
    const { file, side, split, main } = now.current.shell;
    const width = main?.parentElement?.clientWidth ?? 0;
    return pickPane(path, { main: file, side: split ? side : null, split, room: width >= ROOM, editing: editingIn });
  };

  const stopAt = (pane: Pane): Stop => {
    const { file, url, side, split, main } = now.current.shell;
    const panel = now.current.shell.panel();
    const path = pane === "main" ? file : split ? side : null;
    // A second pane that was closed left the reader at the first one's place.
    const seen = path ?? file;
    const at: Pane = path === null ? "main" : pane;
    const spot = path ? spotNow(pane, path)
      : pane === "main" && main ? { frac: main.scrollTop / Math.max(1, main.scrollHeight - main.clientHeight) } : {};
    const page = panel ? panel.page : seen ? pageNow(at, seen) : undefined;
    return { pane, path, url, spot, panel, name: nameOf({ path: panel ? panel.path : seen, page, url }) };
  };

  const go = useCallback((target: Target) => {
    const { shell: s, notice: n } = now.current;
    const pane = paneFor(target.path);
    // Shown one thing after another, the reader still goes back to where they were.
    const from = n?.kind === "shown" && n.pane === pane ? n.from : stopAt(pane);
    s.setSource(null);
    if (pane === "side") s.openSide(target.path, hashOf(target));
    else {
      // The page the keyboard was in goes away, so it goes to the button that leads back.
      const at = document.activeElement;
      if (s.main?.contains(at) && at?.matches(":focus-visible")) lostFocus = Date.now();
      navigate(fileUrl(target.path, hashOf(target)));
      setTurn((t) => t + 1);
    }
    setNotice({ kind: "shown", pane, here: target.path, target, from });
  }, []);

  const back = useCallback((n: Notice, from: Stop) => {
    const s = now.current.shell;
    let pane = from.pane;
    if (from.path) {
      returnTo(pane, from.path, from.spot);
      if (pane === "side") s.openSide(from.path, "");
      else {
        navigate(fileUrl(from.path));
        setTurn((t) => t + 1);
      }
    } else if (pane === "side") {
      closeSide();
      pane = "main";
    } else navigate(from.url);
    // Opening another page closes the slide panel, so there it opens again after.
    if (from.pane === "main") setScroll({ url: from.path ? fileUrl(from.path) : from.url, frac: from.path ? 0 : from.spot.frac ?? 0, panel: from.panel });
    else s.setSource(from.panel);
    setNotice({ ...n, kind: "back", pane, here: pane === "side" ? from.path! : hereOf(from.pane === "side" ? s.file : from.path, from.url) });
  }, []);

  useEffect(() => watchShows(
    (path) => editingIn.has(paneFor(path)),
    (target, offered) => {
      const { file, url, side } = now.current.shell;
      const pane = paneFor(target.path);
      // The editor may have opened since it was asked.
      if (!offered && !editingIn.has(pane)) return go(target);
      setNotice({ kind: "offer", pane, here: pane === "side" ? side ?? "" : hereOf(file, url), target, from: null });
    },
  ), [go]);

  // The reader going somewhere else ends it.
  const { file, url, side, split, main, setSource } = shell;
  useEffect(() => {
    const here = { main: hereOf(file, url), side: split ? side : null };
    setNotice((n) => (n && here[n.pane] !== n.here ? null : n));
  }, [file, url, side, split]);

  useEffect(() => {
    if (!scroll || !main || scroll.url !== url) return;
    setScroll(null);
    setSource(scroll.panel);
    if (scroll.frac) restore(main, byFraction, { frac: scroll.frac });
  }, [scroll, main, url]);

  useVaultEvents((e) => {
    if (e.type !== "change" || e.change.op !== "move" || !e.change.to) return;
    const { path, to } = e.change;
    setNotice((n) => n && followMove(n, (p) => moved(p, path, to)));
  });

  const act = useCallback(() => {
    const n = now.current.notice;
    if (n?.kind === "shown" && n.from) back(n, n.from);
    else if (n) go(n.target);
  }, [go, back]);
  const dismiss = useCallback(() => setNotice(null), []);
  return useMemo(() => ({ notice, act, dismiss, turn }), [notice, act, dismiss, turn]);
}

// When the focus was last lost with a page the keyboard was in, or with the notice's button on it. The
// new button then takes it.
let lostFocus = 0;
const LOST_MS = 3000;

/** The line under a pane's bar while it shows something of Claude's, or just did. A copy of it lies over the first. */
export function ShownNotice({ copy }: { copy?: boolean }) {
  const { notice: n, act, dismiss } = useContext(ShownContext);
  const pane = useContext(PaneContext);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (Date.now() - lostFocus < LOST_MS && document.activeElement === document.body) button.current?.focus({ preventScroll: true });
  }, [n, pane]);
  if (!n || n.pane !== pane) return null;
  const what = nameOf(n.target);
  const from = n.from;
  // In the same file, its name says nothing.
  const same = from && from.path === n.target.path && !n.target.page && !from.panel;
  return (
    <div className="shown" role={copy ? undefined : "status"}>
      <span className="shown-what">
        {n.kind === "shown" ? "Claude opened this for you"
          : n.kind === "offer" ? `Claude has something to show you: ${what}`
          : <>You are back{from && !same && " " + backAt(from)}<span className="hide-sm">{from && !same ? ", where you left it" : " where you were"}</span></>}
      </span>
      <button ref={button} className="btn" type="button" onClick={(e) => {
        lostFocus = e.detail === 0 ? Date.now() : 0; // a mouse click has a count
        act();
      }}>
        <span>{n.kind === "shown" ? (same ? "Back to where you were" : `Back to ${from?.name}`) : n.kind === "offer" ? "Open it" : `Return to ${what}`}</span>
      </button>
      <button className="btn icon-btn" type="button" aria-label="Dismiss" title="Dismiss" onClick={dismiss}><Icon name="close" /></button>
    </div>
  );
}
