// The prototype's shell: the sidebar on the canvas, the page as a sheet, the source panel beside it.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DialogHost } from "../components/Dialog.tsx";
import { Palette } from "../components/Palette.tsx";
import { Sidebar } from "../components/Sidebar.tsx";
import { SourcePanel } from "../components/SourcePanel.tsx";
import { Toasts } from "../components/Toasts.tsx";
import { api, type Entry } from "../lib/api.ts";
import { useVaultEvents } from "../lib/events.ts";
import { LinkIndex } from "../lib/links.ts";
import { courseCode, decodePath, isHidden, kindOf } from "../lib/paths.ts";
import { forgetPdf } from "../lib/pdf.ts";
import { interceptLinks, navigate, useLocation } from "../lib/router.ts";
import { useSchedule } from "../lib/schedule.ts";
import { Dashboard } from "../views/Dashboard.tsx";
import { FileRoute } from "../views/FileRoute.tsx";
import { HistoryView } from "../views/History.tsx";
import { NotFound } from "../views/NotFound.tsx";
import { SettingsView } from "../views/Settings.tsx";
import { SessionsView, SessionView } from "../views/Session.tsx";
import { SkillsView } from "../views/Skills.tsx";
import { TrashView } from "../views/Trash.tsx";
import { AppContext, ScrollRoot, type AppState, type SourceRef } from "./context.tsx";

const narrow = () => window.matchMedia("(max-width:860px)").matches;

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
  const [palette, setPalette] = useState(false);
  const [main, setMain] = useState<HTMLElement | null>(null);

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
  // course in the term's Schedule.md.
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

  const state: AppState = useMemo(() => ({
    username, tree: visible, treeLoaded, folders, links, courseClass, codeClass, openSource: setSource, openPalette, toggleSidebar, signOut,
  }), [username, visible, treeLoaded, folders, links, courseClass, codeClass, openPalette, toggleSidebar, signOut]);

  // A new page starts at the top, with the phone's sidebar and the source panel closed.
  useEffect(() => {
    setSideOpen(false);
    setSource(null);
    main?.scrollTo(0, 0);
  }, [loc.path, main]);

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
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  const p = loc.path;
  const file = p.startsWith("/files/") ? decodePath(p.slice(7)).replace(/\/+$/, "") : null;
  let view;
  if (p === "/") view = <Dashboard />;
  else if (p === "/files") view = <Redirect to="/files/" />;
  else if (file !== null) view = <FileRoute key={p} path={file} hash={loc.hash} />;
  else if (p.startsWith("/history/")) view = <HistoryView key={p} path={decodePath(p.slice(9))} />;
  else if (p === "/sessions") view = <SessionsView />;
  else if (/^\/sessions\/[^/]+$/.test(p)) view = <SessionView key={p} id={decodePath(p.slice(10))} />;
  else if (p === "/trash") view = <TrashView />;
  else if (p === "/settings") view = <SettingsView />;
  else if (p === "/skills" || /^\/skills\/[^/]+$/.test(p)) view = <SkillsView name={decodePath(p.slice(8))} />;
  else view = <NotFound />;

  return (
    <AppContext.Provider value={state}>
      <div className={collapsed ? "app is-collapsed" : "app"}>
        <Sidebar open={sideOpen} current={p} file={file} />
        {sideOpen && <div className="scrim" onClick={() => setSideOpen(false)} />}
        <main className="main" ref={setMain}>
          <ScrollRoot.Provider value={main}>{view}</ScrollRoot.Provider>
        </main>
        {source && <SourcePanel source={source} onClose={() => setSource(null)} />}
      </div>
      {palette && <Palette onClose={() => setPalette(false)} />}
      <DialogHost />
      <Toasts />
    </AppContext.Provider>
  );
}

function Redirect({ to }: { to: string }) {
  useEffect(() => navigate(to, { replace: true }), [to]);
  return null;
}
