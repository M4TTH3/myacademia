// The sessions from /api/sessions, shared by the sidebar, the dashboard and the session view.

import { useEffect, useState } from "react";
import { api, type Session } from "./api.ts";
import { onVaultEvent } from "./events.ts";
import { concerns, live } from "./live.ts";

export interface Sessions {
  sessions: Session[];
  /** The session the web app's edits are recorded in, or "". */
  current: string;
}

const inSessions = (p: string) => p === "Sessions" || p.startsWith("Sessions/");

const store = live<Sessions>(
  () => api.sessions().then((s) => ({ sessions: s.sessions ?? [], current: s.current ?? "" })),
  inSessions,
);
const none: Sessions = { sessions: [], current: "" };

export const reloadSessions = store.reload;

/** The sessions, most recent first, or null until they have loaded. None if they could not be. */
export function useSessions(): Sessions | null {
  const failed = store.useFailed();
  return store.use() ?? (failed ? none : null);
}

export const sessionUrl = (id: string) => "/sessions/" + encodeURIComponent(id);

export interface SessionNode {
  session: Session;
  children: SessionNode[];
  /** The latest activity in this session or any below it. */
  latest: number;
}

/** Sessions nested under their parents, each level most recent first. */
export function nest(list: Session[]): SessionNode[] {
  const nodes = new Map(list.map((s) => [s.id, { session: s, children: [] as SessionNode[], latest: Date.parse(s.lastActive) }]));
  const roots: SessionNode[] = [];
  for (const n of nodes.values()) {
    const parent = n.session.parent ? nodes.get(n.session.parent) : undefined;
    if (parent) parent.children.push(n);
    else roots.push(n);
  }
  const order = (ns: SessionNode[]): number => {
    let latest = 0;
    for (const n of ns) {
      n.latest = Math.max(n.latest, order(n.children));
      latest = Math.max(latest, n.latest);
    }
    ns.sort((a, b) => b.latest - a.latest || a.session.title.localeCompare(b.session.title));
    return latest;
  };
  order(roots);
  return roots;
}

/** What a session holds, in words: "12 points kept", or its files when it has no points yet. */
export function sessionSummary(s: Session): string {
  if (s.points > 0) return s.points === 1 ? "1 point kept" : `${s.points} points kept`;
  if (s.fileCount > 0) return s.fileCount === 1 ? "1 file" : `${s.fileCount} files`;
  return "Nothing kept yet";
}

/** The sessions that touched the file at path, kept current. */
export function useTouching(path: string): Session[] {
  const [list, setList] = useState<Session[]>([]);
  useEffect(() => {
    let live = true;
    let t: ReturnType<typeof setTimeout> | undefined;
    const load = () => api.sessions(path).then((r) => live && setList(r.sessions ?? []), () => live && setList([]));
    load();
    const stop = onVaultEvent((e) => {
      if (!concerns(e, inSessions)) return;
      clearTimeout(t);
      t = setTimeout(load, 400);
    });
    return () => {
      live = false;
      clearTimeout(t);
      stop();
    };
  }, [path]);
  return list;
}
