// The sidebar: dashboard, the file tree, the latest sessions nested under their parents, then skills and settings.

import { useMemo, useState, type ReactNode } from "react";
import { useApp } from "../app/context.tsx";
import type { Entry } from "../lib/api.ts";
import { ext, fileUrl, kindOf, parentOf, stem } from "../lib/paths.ts";
import { nest, sessionUrl, useSessions, type SessionNode } from "../lib/sessions.ts";
import { toggleTheme } from "../lib/theme.ts";
import { Icon } from "./Icon.tsx";

const mac = /Mac|iPhone|iPad/.test(navigator.userAgent);

/** current is the page's URL path, file the vault path it shows if any. */
export function Sidebar({ open, current, file }: { open: boolean; current: string; file: string | null }) {
  const { openPalette, openShortcuts } = useApp();
  return (
    <aside className={open ? "side is-open" : "side"} aria-label="Main">
      <a className="brand" href="/"><span className="brand-mark">m</span>myacademia</a>
      <button className="search-btn" type="button" onClick={openPalette}>
        <Icon name="search" />Search <kbd>{mac ? "⌘ K" : "Ctrl K"}</kbd>
      </button>
      <nav>
        <a className={"nav-item" + (current === "/" ? " is-current" : "")} href="/" aria-current={current === "/" ? "page" : undefined}>
          <Icon name="home" />Dashboard
        </a>
        <div className="nav-label">Files</div>
        <Tree current={file} />
        <a className={"nav-item trash-link" + (current === "/trash" ? " is-current" : "")} href="/trash">
          <Icon name="trash" />Trash
        </a>
        <SessionTree current={current} />
      </nav>
      <div className="side-foot">
        <a className={"nav-item" + (current.startsWith("/skills") ? " is-current" : "")} href="/skills"
          aria-current={current.startsWith("/skills") ? "page" : undefined}>
          <Icon name="skill" />Skills
        </a>
        <div className="row">
          <a className={"nav-item" + (current === "/settings" ? " is-current" : "")} href="/settings"
            aria-current={current === "/settings" ? "page" : undefined}>
            <Icon name="settings" />Settings
          </a>
          <button className="btn icon-btn keys-btn" type="button" onClick={openShortcuts} aria-label="Keyboard shortcuts" title="Keyboard shortcuts">
            <Icon name="keyboard" />
          </button>
          <button className="btn icon-btn" type="button" onClick={toggleTheme} aria-label="Switch between light and dark" title="Light or dark">
            <Icon name="theme" />
          </button>
        </div>
      </div>
    </aside>
  );
}

const SHOWN = 8;

function SessionTree({ current }: { current: string }) {
  const state = useSessions();
  const roots = useMemo(() => nest(state?.sessions ?? []), [state]);
  if (roots.length === 0) return null;
  const render = (ns: SessionNode[]): ReactNode => ns.map((n) => {
    const href = sessionUrl(n.session.id);
    const here = current === href;
    return (
      <li key={n.session.id}>
        <a href={href} className={here ? "is-current" : undefined} aria-current={here ? "page" : undefined} title={n.session.title}>
          <span>{n.session.title}</span>
        </a>
        {n.children.length > 0 && <ul>{render(n.children)}</ul>}
      </li>
    );
  });
  return (
    <>
      <div className="nav-label">
        <a href="/sessions" aria-current={current === "/sessions" ? "page" : undefined}>Sessions</a>
      </div>
      <ul className="tree">
        {render(roots.slice(0, SHOWN))}
        {roots.length > SHOWN && <li><a href="/sessions" className="more">All sessions</a></li>}
      </ul>
    </>
  );
}

// Files before folders, as in the prototype. The folder page lists folders first.
function sortEntries(a: Entry, b: Entry): number {
  if (a.type !== b.type) return a.type === "folder" ? 1 : -1;
  return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
}

function Tree({ current }: { current: string | null }) {
  const { tree, courseClass, treeLoaded } = useApp();
  const children = useMemo(() => {
    const m = new Map<string, Entry[]>();
    for (const e of tree) {
      const p = parentOf(e.path);
      const list = m.get(p);
      if (list) list.push(e);
      else m.set(p, [e]);
    }
    for (const list of m.values()) list.sort(sortEntries);
    return m;
  }, [tree]);

  // Folders the reader opened or closed. The way to the current page is open too.
  const [toggled, setToggled] = useState<Map<string, boolean>>(new Map());
  const isOpen = (p: string) => {
    const t = toggled.get(p);
    if (t !== undefined) return t;
    return current !== null && (current === p || current.startsWith(p + "/"));
  };
  const toggle = (p: string) => setToggled((m) => new Map(m).set(p, !isOpen(p)));

  const render = (dir: string): ReactNode => {
    const list = children.get(dir) ?? [];
    return list.map((e) => {
      const here = current === e.path;
      if (e.type === "folder") {
        const open = isOpen(e.path);
        const course = parentOf(e.path) && !parentOf(parentOf(e.path)) ? courseClass(e.path) : "";
        return (
          <li key={e.path}>
            <div className={"tree-folder" + (open ? " is-open" : "") + (here ? " is-current" : "")}>
              <button type="button" className="chev" aria-expanded={open} aria-label={(open ? "Hide " : "Show ") + e.name}
                onClick={() => toggle(e.path)} />
              <a href={fileUrl(e.path)} className={course} aria-current={here ? "page" : undefined}
                onClick={() => { if (!open) toggle(e.path); }}>
                {course && <span className="dot" />}<span>{e.name}</span>
              </a>
            </div>
            {open && <ul>{(children.get(e.path)?.length ?? 0) > 0 ? render(e.path) : <li><span className="empty">Empty</span></li>}</ul>}
          </li>
        );
      }
      const x = ext(e.path);
      return (
        <li key={e.path}>
          <a href={fileUrl(e.path)} className={here ? "is-current" : undefined} aria-current={here ? "page" : undefined} title={e.name}>
            <span>{x ? stem(e.path) : e.name}</span>
            {x && kindOf(e.path) !== "markdown" && <span className="ext">{x}</span>}
          </a>
        </li>
      );
    });
  };

  if (!treeLoaded) return null;
  if (tree.length === 0) return <p className="tree"><span className="empty">No files yet</span></p>;
  return <ul className="tree">{render("")}</ul>;
}
