// Tabs: files kept open at the place they were left, over the panes. A session's own tabs show with
// the session, and Leave goes back to the usual ones.

import { useContext, useMemo, type MouseEvent } from "react";
import { PaneContext, useApp } from "../app/context.tsx";
import { displayName, fileUrl, kindOf } from "../lib/paths.ts";
import { sessionUrl, useSessions } from "../lib/sessions.ts";
import { enterSession, openIn, togglePin, useWs, workspace } from "../lib/tabs.ts";
import type { Pane } from "../lib/workspace.ts";
import { Icon, kindIcon } from "./Icon.tsx";

const plain = (e: MouseEvent) => e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;

/** file is what the main pane shows. Clicking a tab opens it in the pane last used. */
export function TabStrip({ file, focus }: { file: string | null; focus: Pane }) {
  const app = useApp();
  const tabs = useWs((s) => s.workspace.tabs);
  const side = useWs((s) => s.workspace.side?.path ?? null);
  const session = useWs((s) => s.session);
  const sessions = useSessions();
  const known = useMemo(() => new Set(app.tree.map((e) => e.path)), [app.tree]);
  if (!tabs.length && !session) return null;
  const title = sessions?.sessions.find((s) => s.id === session)?.title ?? session;

  return (
    <nav className="tabs" aria-label="Tabs">
      {session && (
        <span className="tab-session">
          <a href={sessionUrl(session)} title="The session you are in: these are its tabs">{title}</a>
          <button className="btn btn-quiet" type="button" onClick={() => enterSession("")} title="Go back to your usual tabs">Leave</button>
        </span>
      )}
      {tabs.map((t) => {
        // Moved or deleted: kept, struck through, until it comes back or is closed.
        const gone = app.treeLoaded && !known.has(t.path);
        const cls = ["tab", t.path === file && "is-main", t.path === side && "is-side", gone && "is-gone"].filter(Boolean).join(" ");
        const name = displayName(t.path);
        return (
          <div key={t.path} className={cls}>
            <a href={fileUrl(t.path)} title={gone ? `${t.path} is not there any more` : t.path} aria-current={t.path === file ? "page" : undefined}
              onClick={(e) => {
                if (focus === "side" && plain(e)) {
                  e.preventDefault();
                  openIn("side", t.path);
                }
              }}>
              <Icon name={app.folders.has(t.path) ? "folder" : kindIcon(kindOf(t.path))} /><span>{name}</span>
            </a>
            <button className="tab-close" type="button" aria-label={`Close the tab ${name}`}
              onClick={() => workspace.do({ op: "unpin", path: t.path })}>
              <Icon name="close" />
            </button>
          </div>
        );
      })}
    </nav>
  );
}

/** Keeps the file as a tab, or closes its tab. */
export function PinButton({ path }: { path: string }) {
  const pane = useContext(PaneContext);
  const on = useWs((s) => s.workspace.tabs.some((t) => t.path === path));
  const label = on ? "Close its tab" : "Keep as a tab";
  return (
    <button className="btn icon-btn" type="button" aria-pressed={on} aria-label={label} title={label + " (Alt+P)"}
      onClick={() => togglePin(pane, path)}>
      <Icon name="pin" />
    </button>
  );
}
