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

function stored(path: string): string | null {
  try {
    return localStorage.getItem(key(path));
  } catch {
    return null; // storage may be off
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

export function keepDraft(path: string, text: string, base: string) {
  try {
    localStorage.setItem(key(path), JSON.stringify({ text, base, at: new Date().toISOString() }));
  } catch {
    return; // storage is off or full
  }
  tell();
}

export function dropDraft(path: string) {
  if (stored(path) === null) return;
  try {
    localStorage.removeItem(key(path));
  } catch {
    return;
  }
  tell();
}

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
