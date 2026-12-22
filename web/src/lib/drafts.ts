// Text the server does not have yet, kept in this browser until a save works.

import { useMemo, useSyncExternalStore } from "react";

export interface Draft {
  text: string;
  /** The hash of the version the text was written over. */
  base: string;
  at: string;
}

const key = (path: string) => "draft:" + path;
const listeners = new Set<() => void>();
const tell = () => {
  for (const l of listeners) l();
};

/** Drafts the storage refused, off or full. They last as long as the page. */
const memory = new Map<string, string>();

function stored(path: string): string | null {
  const held = memory.get(key(path));
  if (held !== undefined) return held;
  try {
    return localStorage.getItem(key(path));
  } catch {
    return null;
  }
}

function put(path: string, raw: string) {
  try {
    localStorage.setItem(key(path), raw);
    memory.delete(key(path));
  } catch {
    memory.set(key(path), raw);
  }
}

function remove(path: string) {
  memory.delete(key(path));
  try {
    localStorage.removeItem(key(path));
  } catch {
    // storage is off
  }
}

function read(raw: string | null): Draft | null {
  if (!raw) return null;
  try {
    const d = JSON.parse(raw);
    return typeof d.text === "string" && typeof d.base === "string" && typeof d.at === "string" ? d : null;
  } catch {
    return null;
  }
}

export const draftOf = (path: string): Draft | null => read(stored(path));

/** Whether path's draft outlives the page. */
export const lasts = (path: string) => !memory.has(key(path));

export function keepDraft(path: string, text: string, base: string) {
  put(path, JSON.stringify({ text, base, at: new Date().toISOString() }));
  tell();
}

export function dropDraft(path: string) {
  if (stored(path) === null) return;
  remove(path);
  tell();
}

/** Drafts follow a file or folder that moved. One whose new path has a draft already stays. */
export function moveDrafts(from: string, to: string) {
  const keys = new Set(memory.keys());
  try {
    for (let i = 0; i < localStorage.length; i++) keys.add(localStorage.key(i) ?? "");
  } catch {
    // storage is off
  }
  for (const k of keys) {
    const path = k.slice(key("").length);
    if (k !== key(path) || (path !== from && !path.startsWith(from + "/"))) continue;
    const next = to + path.slice(from.length);
    const raw = stored(path);
    if (raw === null || stored(next) !== null) continue;
    remove(path);
    put(next, raw);
  }
  tell();
}

globalThis.window?.addEventListener("beforeunload", (e) => {
  if (memory.size > 0) e.preventDefault();
});

function subscribe(fn: () => void) {
  listeners.add(fn);
  window.addEventListener("storage", fn); // another window
  return () => {
    listeners.delete(fn);
    window.removeEventListener("storage", fn);
  };
}

/** The draft kept for path, current while the component is mounted. */
export function useDraft(path: string): Draft | null {
  const raw = useSyncExternalStore(subscribe, () => stored(path));
  return useMemo(() => read(raw), [raw]);
}
