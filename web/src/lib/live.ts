// Something the server keeps, shared by every view that shows it. It loads when the first view needs
// it, and again when a change in the vault matters to it or the event stream reconnects.

import { useSyncExternalStore } from "react";
import { onVaultEvent, type VaultEvent } from "./events.ts";

/** Whether a vault event matters to something that depends on the paths matters accepts. */
export function concerns(e: VaultEvent, matters: (path: string) => boolean): boolean {
  if (e.type === "reconnect") return true;
  const c = e.change;
  return c.folder || matters(c.path) || (!!c.to && matters(c.to));
}

export interface Live<T> {
  /** The value, or null until it has loaded. */
  get(): T | null;
  /** Shows value now. A load under way may be older, so it is ignored. */
  set(value: T): void;
  reload(): void;
  use(): T | null;
  /** Whether the last load failed. */
  useFailed(): boolean;
}

export function live<T>(load: () => Promise<T>, matters: (path: string) => boolean): Live<T> {
  let value: T | null = null;
  let failed = false;
  let seq = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stop: (() => void) | null = null;
  const subscribers = new Set<() => void>();
  const show = (v: T | null, f: boolean) => {
    value = v;
    failed = f;
    for (const fn of subscribers) fn();
  };
  const reload = () => {
    const id = ++seq;
    load().then((v) => id === seq && show(v, false), () => id === seq && show(value, true));
  };
  const subscribe = (fn: () => void) => {
    subscribers.add(fn);
    if (!stop) {
      stop = onVaultEvent((e) => {
        if (!concerns(e, matters)) return;
        clearTimeout(timer);
        timer = setTimeout(reload, 250);
      });
      reload();
    }
    return () => {
      subscribers.delete(fn);
      if (subscribers.size > 0) return;
      stop?.();
      stop = null;
      clearTimeout(timer);
    };
  };
  return {
    get: () => value,
    set: (v) => {
      seq++;
      show(v, failed);
    },
    reload,
    use: () => useSyncExternalStore(subscribe, () => value, () => value),
    useFailed: () => useSyncExternalStore(subscribe, () => failed, () => failed),
  };
}
