// One EventSource on /api/events for the whole app. After a dropped connection views get a
// "reconnect", since the stream has no replay.

import { useEffect, useRef } from "react";
import { parentOf } from "./paths.ts";

export interface Change {
  op: "create" | "write" | "restore" | "mkdir" | "move" | "delete";
  path: string;
  to?: string;
  folder: boolean;
  hash?: string;
  actor: string;
}

export type VaultEvent = { type: "change"; change: Change } | { type: "reconnect" };
type Listener = (e: VaultEvent) => void;

const listeners = new Set<Listener>();
let source: EventSource | null = null;
let retry: ReturnType<typeof setTimeout> | undefined;
let dropped = false;

// One failing view must not keep the event from the others.
function emit(e: VaultEvent) {
  for (const l of listeners) {
    try {
      l(e);
    } catch (err) {
      reportError(err);
    }
  }
}

export function connectEvents() {
  if (source) return;
  const es = new EventSource("/api/events");
  source = es;
  es.addEventListener("open", () => {
    if (dropped) emit({ type: "reconnect" });
    dropped = false;
  });
  es.addEventListener("change", (m) => {
    let change: Change;
    try {
      change = JSON.parse((m as MessageEvent).data);
    } catch {
      return; // a malformed event
    }
    emit({ type: "change", change });
  });
  es.addEventListener("error", () => {
    dropped = true;
    // The browser retries by itself until it gives up (CLOSED, say a 503 after a restart).
    if (es.readyState === EventSource.CLOSED) {
      source = null;
      clearTimeout(retry);
      retry = setTimeout(connectEvents, 5000);
    }
  });
}

export function disconnectEvents() {
  clearTimeout(retry);
  source?.close();
  source = null;
  dropped = false;
}

/** Calls fn for every vault event until the returned function is called. */
export function onVaultEvent(fn: Listener): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

/** Calls fn for every vault event while the component is mounted. */
export function useVaultEvents(fn: Listener) {
  const ref = useRef(fn);
  ref.current = fn;
  useEffect(() => onVaultEvent((e) => ref.current(e)), []);
}

/** Whether a change touches path itself, or a folder holding it. */
export function touches(c: Change, path: string): boolean {
  const within = (p: string | undefined) => !!p && (p === path || (c.folder && path.startsWith(p + "/")));
  return within(c.path) || within(c.to);
}

/** Whether an event may have changed what is shown for path. */
export function affects(e: VaultEvent, path: string): boolean {
  return e.type === "reconnect" || touches(e.change, path);
}

/** The folders a change happened in, before and after. */
export function parents(c: Change): string[] {
  return c.to ? [parentOf(c.path), parentOf(c.to)] : [parentOf(c.path)];
}
