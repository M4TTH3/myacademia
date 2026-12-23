// The prototype's shell: the sidebar on the canvas, the page as a sheet, the source panel beside it.
// Over the page, the tabs. Beside it, when split, a second page.

import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type Dispatch, type MouseEvent, type SetStateAction } from "react";
import { DialogHost } from "../components/Dialog.tsx";
import { Palette } from "../components/Palette.tsx";
import { Shortcuts } from "../components/Shortcuts.tsx";
import { Sidebar } from "../components/Sidebar.tsx";
import type { PdfPagesHandle } from "../components/Pdf.tsx";
import { SourcePanel } from "../components/SourcePanel.tsx";
import { TabStrip } from "../components/Tabs.tsx";
import { Toasts } from "../components/Toasts.tsx";
import { api, type Entry } from "../lib/api.ts";
import { useVaultEvents } from "../lib/events.ts";
import { LinkIndex } from "../lib/links.ts";
import { courseCode, decode, decodePath, isHidden, kindOf } from "../lib/paths.ts";
import { forgetPdf } from "../lib/pdf.ts";
import { interceptLinks, navigate, useLocation } from "../lib/router.ts";
import { useSchedule } from "../lib/schedule.ts";
import { closeSide, openIn, showMain, stepTab, togglePin, useWorkspaceSync, useWs } from "../lib/tabs.ts";
import { viewing, watchViewing } from "../lib/viewing.ts";
import type { Pane } from "../lib/workspace.ts";
import { Dashboard } from "../views/Dashboard.tsx";
import { FileRoute } from "../views/FileRoute.tsx";
import { HistoryView } from "../views/History.tsx";
import { NotFound } from "../views/NotFound.tsx";
import { SettingsView } from "../views/Settings.tsx";
import { SessionsView, SessionView } from "../views/Session.tsx";
import { SkillsView } from "../views/Skills.tsx";
import { TrashView } from "../views/Trash.tsx";
import { AppContext, PaneContext, ScrollRoot, type AppState, type SourceRef } from "./context.tsx";
import { ShownContext, useShown } from "./Shown.tsx";

const phone = window.matchMedia("(max-width:860px)");
const narrow = () => phone.matches;
const watchNarrow = (fn: () => void) => {
  phone.addEventListener("change", fn);
  return () => phone.removeEventListener("change", fn);
};

// For key events without a key position.
const byKey: Record<string, string> = { ".": "Period", ",": "Comma", p: "KeyP", "\\": "Backslash" };

/** Keys typed into a field or the editor are text, not shortcuts. */
const typing = (t: EventTarget | null) =>
  t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || !!t.closest(".editor-host"));

const sameShape = (a: Entry[], b: Entry[]) => a.length === b.length && a.every((e, i) => e.path === b[i].path && e.type === b[i].type);

export function Shell({ username, onSignedOut }: { username: string; onSignedOut: () => void }) {
  const loc = useLocation();
  const [tree, setTree] = useState<Entry[]>([]);
  const [treeLoaded, setTreeLoaded] = useState(false);
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return localStorage.getItem("sidebar") === "collapsed";
    } catch {
      return false;
    }
  });
  const [sideOpen, setSideOpen] = useState(false); // on a phone
  const [source, setSource] = useState<SourceRef | null>(null);
  const sourcePage = useRef(1); // the page of it being read
  const sourcePages = useRef<PdfPagesHandle>(null);
  // What the second pane was asked to open. turn grows with each time Claude shows something in it.
  const [target, setTarget] = useState({ path: "", hash: "", turn: 0 });
  const [palette, setPalette] = useState(false);
  const [shortcuts, setShortcuts] = useState(false);
  const [main, setMain] = useState<HTMLElement | null>(null);
  const [focus, setFocus] = useState<Pane>("main");

  useWorkspaceSync();
  const loaded = useWs((s) => s.loaded);
  const sidePath = useWs((s) => s.workspace.side?.path ?? null);
  // A phone shows one pane: the second one stays saved for a wider screen.
  const split = !useSyncExternalStore(watchNarrow, narrow) && sidePath !== null;
  const pane: Pane = split ? focus : "main";

  const reloadTree = useCallback(() => {
    api.tree().then((t) => {
      // Sizes and times are not shown, so an unchanged shape keeps the old array and nothing redraws.
      setTree((old) => (sameShape(old, t.entries) ? old : t.entries));
      setTreeLoaded(true);
    }, () => setTreeLoaded(true));
  }, []);
  useEffect(reloadTree, [reloadTree]);

  // Reload the tree once per burst of changes. A plain write adds, moves and removes nothing.
  const pending = useRef<ReturnType<typeof setTimeout>>(undefined);
  useVaultEvents((e) => {
    if (e.type === "reconnect") forgetPdf();
    else if (kindOf(e.change.path) === "pdf") forgetPdf(e.change.path);
    if (e.type === "change" && e.change.op === "write") return;
    clearTimeout(pending.current);
    pending.current = setTimeout(reloadTree, 250);
  });

  // On the body, so React's own click handlers, which run at #root, can cancel a link first.
  useEffect(() => interceptLinks(document.body), []);

  const visible = useMemo(() => tree.filter((e) => !isHidden(e.path)), [tree]);
  const links = useMemo(() => new LinkIndex(visible.filter((e) => e.type === "file").map((e) => e.path)), [visible]);
  const folders = useMemo(() => new Set(["", ...visible.filter((e) => e.type === "folder").map((e) => e.path)]), [visible]);

  // Each course gets a colour, in name order within its term. A course is a course folder or a
  // course in a Schedule.md.
  const schedule = useSchedule();
  const courses = useMemo(() => {
    const byTerm = new Map<string, Set<string>>();
    const add = (term: string, code: string) => {
      const set = byTerm.get(term) ?? new Set();
      set.add(term + "/" + code);
      byTerm.set(term, set);
    };
    for (const e of visible) {
      const segs = e.path.split("/");
      if (e.type === "folder" && segs.length === 2 && courseCode.test(segs[1])) add(segs[0], segs[1]);
    }
    for (const f of schedule?.schedules ?? []) {
      for (const c of f.courses) add(f.term, c.code);
    }
    const cls = new Map<string, string>();
    for (const set of byTerm.values()) {
      [...set].sort((a, b) => a.localeCompare(b)).forEach((p, i) => cls.set(p, "c" + ((i % 6) + 1)));
    }
    return cls;
  }, [visible, schedule]);
  const courseClass = useCallback((p: string) => {
    const segs = p.split("/");
    return segs.length >= 2 ? courses.get(segs[0] + "/" + segs[1]) ?? "" : "";
  }, [courses]);
  const codeClass = useCallback((code: string) => {
    const c = code.toLowerCase();
    for (const [k, v] of courses) if (k.toLowerCase().endsWith("/" + c)) return v;
    return "";
  }, [courses]);

  const toggleSidebar = useCallback(() => {
    if (narrow()) {
      setSideOpen(true);
      return;
    }
    setCollapsed((c) => {
      try {
        localStorage.setItem("sidebar", c ? "open" : "collapsed");
      } catch {
        // storage may be off
      }
      return !c;
    });
  }, []);

  const signOut = useCallback(() => {
    api.signOut().finally(onSignedOut);
  }, [onSignedOut]);

  const openPalette = useCallback(() => setPalette(true), []);
  const openShortcuts = useCallback(() => setShortcuts(true), []);

  const state: AppState = useMemo(() => ({
    username, tree: visible, treeLoaded, folders, links, courseClass, codeClass, openSource: setSource, openPalette, openShortcuts, toggleSidebar, signOut,
  }), [username, visible, treeLoaded, folders, links, courseClass, codeClass, openPalette, openShortcuts, toggleSidebar, signOut]);

  // A new page starts at the top, with the phone's sidebar and the source panel closed.
  useEffect(() => {
    setSideOpen(false);
    setSource(null);
    setFocus("main");
    main?.scrollTo(0, 0);
  }, [loc.path, main]);

  const p = loc.path;
  const file = p.startsWith("/files/") ? decodePath(p.slice(7)).replace(/\/+$/, "") : null;

  const openSide = useCallback((path: string, hash: string) => {
    setTarget((t) => ({ path, hash, turn: t.turn + 1 }));
    openIn("side", path);
  }, []);
  const shown = useShown({
    file, url: p, side: sidePath, split, main, panel: () => source && { path: source.path, page: sourcePage.current, at: sourcePages.current?.top() ?? source.at }, setSource, openSide,
  });

  // The main pane's place follows the address. Not before the workspace loads, or its saved place would go.
  useEffect(() => {
    if (loaded && file) showMain(file);
  }, [file, loaded]);

  // A place asked for in the second pane is not for the next file there.
  useEffect(() => setTarget((t) => (!t.hash || (split && t.path === sidePath) ? t : { ...t, hash: "" })), [split, sidePath]);

  // Claude can ask what is open.
  useEffect(watchViewing, []);
  useEffect(() => {
    const [, page, rest = ""] = p.split("/");
    const main = file ? { path: file }
      : page === "sessions" && rest ? { path: `Sessions/${decodePath(rest)}/Recap.md` }
      : page === "history" ? { name: page, path: decodePath(p.slice(9)) }
      : { name: !page ? "dashboard" : ["files", "sessions", "trash", "settings", "skills"].includes(page) ? page : "missing" };
    viewing({ main, split });
  }, [p, file, split]);
  const seeSource = useCallback((path: string, page: number) => {
    sourcePage.current = page;
    viewing({ panel: { path, page } });
  }, []);
  useEffect(() => {
    if (source) seeSource(source.path, source.page);
    else viewing({ panel: null });
  }, [source]);

  const keys = useRef({ file, pane, sidePath, split });
  keys.current = { file, pane, sidePath, split };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPalette(true);
      }
      if (e.key === "Escape" && !document.querySelector("dialog[open]")) {
        setPalette(false);
        setSource(null);
        setSideOpen(false);
      }
      if (e.key === "?" && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(e.target) && !document.querySelector("dialog[open], .palette")) {
        e.preventDefault();
        setShortcuts(true);
      }
      // Alt+. and Alt+, step through the tabs, Alt+P keeps a tab, Alt+\ splits. By key position, so other layouts work.
      if (!e.altKey || e.ctrlKey || e.metaKey || typing(e.target)) return;
      const k = keys.current;
      const here = k.pane === "side" ? k.sidePath : k.file;
      const code = e.code || byKey[e.key.toLowerCase()];
      if (code === "Period" || code === "Comma") stepTab(k.pane, here, code === "Period" ? 1 : -1);
      else if (code === "KeyP" && here) togglePin(k.pane, here);
      else if (code === "Backslash" && !narrow()) {
        if (k.split) closeSide();
        else if (k.file) openIn("side", k.file);
      } else return;
      e.preventDefault();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  let view;
  if (p === "/") view = <Dashboard />;
  else if (p === "/files") view = <Redirect to="/files/" />;
  else if (file !== null) view = <FileRoute key={`${p} ${shown.turn}`} path={file} hash={loc.hash} />;
  else if (p.startsWith("/history/")) view = <HistoryView key={p} path={decodePath(p.slice(9))} />;
  else if (p === "/sessions") view = <SessionsView />;
  else if (/^\/sessions\/[^/]+$/.test(p)) view = <SessionView key={p} id={decodePath(p.slice(10))} />;
  else if (p === "/trash") view = <TrashView />;
  else if (p === "/settings") view = <SettingsView />;
  else if (p === "/skills" || /^\/skills\/[^/]+$/.test(p)) view = <SkillsView name={decodePath(p.slice(8))} />;
  else view = <NotFound />;

  return (
    <AppContext.Provider value={state}>
      <ShownContext.Provider value={shown}>
        <div className={collapsed ? "app is-collapsed" : "app"}>
          <Sidebar open={sideOpen} current={p} file={file} />
          {sideOpen && <div className="scrim" onClick={() => setSideOpen(false)} />}
          <div className="work">
            <TabStrip file={file} focus={pane} />
            <div className={split ? "panes is-split" : "panes"}>
              <main className={split && pane === "main" ? "main is-focused" : "main"} ref={setMain}
                onPointerDownCapture={() => setFocus("main")} onFocusCapture={() => setFocus("main")}>
                <ScrollRoot.Provider value={main}>{view}</ScrollRoot.Provider>
              </main>
              {split && <SidePane path={sidePath} target={target} setTarget={setTarget} focused={pane === "side"} onFocus={() => setFocus("side")} />}
            </div>
          </div>
          {source && <SourcePanel source={source} pages={sourcePages} onClose={() => setSource(null)} onPage={(n) => seeSource(source.path, n)} />}
        </div>
        {palette && <Palette onClose={() => setPalette(false)} />}
        {shortcuts && <Shortcuts onClose={() => setShortcuts(false)} />}
        <DialogHost />
        <Toasts />
      </ShownContext.Provider>
    </AppContext.Provider>
  );
}

interface Target {
  path: string;
  hash: string;
  turn: number;
}

/** The second pane: a file or folder page of its own. Links to files in it open in it. */
function SidePane({ path, target, setTarget, focused, onFocus }: {
  path: string;
  /** A place a link or Claude asked for, kept with its file so it applies once that file is shown. */
  target: Target;
  setTarget: Dispatch<SetStateAction<Target>>;
  focused: boolean;
  onFocus: () => void;
}) {
  const [el, setEl] = useState<HTMLElement | null>(null);
  // A block: scrollTo returns a promise in newer browsers, which React would take for a cleanup.
  useEffect(() => {
    el?.scrollTo(0, 0);
  }, [path, el]);

  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = (e.target as Element).closest?.("a");
    const href = a && !a.target && !a.hasAttribute("download") ? a.getAttribute("href") ?? "" : "";
    let to = "";
    let hash = "";
    if (href.startsWith("#")) [to, hash] = [path, decode(href.slice(1))];
    else if (href.startsWith("/files/")) {
      const [p, h = ""] = href.slice(7).split("#");
      [to, hash] = [decodePath(p).replace(/\/+$/, ""), decode(h)];
    }
    if (!to) return; // the vault's root and other pages open in the main pane
    e.preventDefault();
    setTarget((t) => ({ ...t, path: to, hash }));
    openIn("side", to);
  };

  return (
    <section className={focused ? "main pane-side is-focused" : "main pane-side"} ref={setEl} aria-label="Second pane"
      onPointerDownCapture={onFocus} onFocusCapture={onFocus} onClick={onClick}>
      <PaneContext.Provider value="side">
        <ScrollRoot.Provider value={el}>
          {el && <FileRoute key={`${path} ${target.turn}`} path={path} hash={target.path === path ? target.hash : ""} />}
        </ScrollRoot.Provider>
      </PaneContext.Provider>
    </section>
  );
}

function Redirect({ to }: { to: string }) {
  useEffect(() => navigate(to, { replace: true }), [to]);
  return null;
}
