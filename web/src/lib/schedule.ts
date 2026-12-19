// The schedule from /api/schedule, shared by every view that shows it. It reloads when a
// Schedule.md or a folder changes, or the event stream reconnects.

import { useSyncExternalStore } from "react";
import { api, type Schedule, type ScheduleItem } from "./api.ts";
import { onVaultEvent, type VaultEvent } from "./events.ts";
import { baseName } from "./paths.ts";

let current: Schedule | null = null;
let failed = false;
let seq = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let stopEvents: (() => void) | null = null;
const subscribers = new Set<() => void>();

function set(s: Schedule | null, f = false) {
  current = s;
  failed = f;
  for (const fn of subscribers) fn();
}

export function reloadSchedule() {
  const id = ++seq;
  api.schedule().then((s) => {
    if (id === seq) set(s);
  }, () => {
    if (id === seq) set(current, true);
  });
}

const isSchedule = (p?: string) => !!p && baseName(p).toLowerCase() === "schedule.md";

function changed(e: VaultEvent): boolean {
  if (e.type === "reconnect") return true;
  const c = e.change;
  return c.folder || isSchedule(c.path) || isSchedule(c.to);
}

function subscribe(fn: () => void): () => void {
  subscribers.add(fn);
  if (!stopEvents) {
    stopEvents = onVaultEvent((e) => {
      if (!changed(e)) return;
      clearTimeout(timer);
      timer = setTimeout(reloadSchedule, 250);
    });
    reloadSchedule();
  }
  return () => {
    subscribers.delete(fn);
    if (subscribers.size === 0 && stopEvents) {
      stopEvents();
      stopEvents = null;
      clearTimeout(timer);
    }
  };
}

/** The schedule, or null until it has loaded. */
export function useSchedule(): Schedule | null {
  return useSyncExternalStore(subscribe, () => current);
}

/** Whether the last load failed. */
export function useScheduleFailed(): boolean {
  return useSyncExternalStore(subscribe, () => failed);
}

let queue: Promise<unknown> = Promise.resolve();

/**
 * Ticks an item on or off. It shows at once. Ticks are sent one at a time, each with the hash the
 * last one left, so quick ticks need not wait for a reload. A refusal reloads the schedule and is passed on.
 */
export function tick(it: ScheduleItem, done: boolean): Promise<void> {
  const put = (fn: (i: ScheduleItem) => ScheduleItem, hash?: string) => {
    if (!current) return;
    set({
      schedules: hash ? current.schedules.map((f) => (f.path === it.path ? { ...f, hash } : f)) : current.schedules,
      items: current.items.map((i) => (i.id === it.id ? fn(i) : i)),
    });
  };
  put((i) => ({ ...i, done }));
  const run = queue.then(async () => {
    const hash = current?.schedules.find((f) => f.path === it.path)?.hash ?? "";
    try {
      const res = await api.tickItem(it.id, done, hash);
      seq++; // a load under way may have read the file before this change
      put(() => res.item, res.file.hash);
    } catch (e) {
      reloadSchedule();
      throw e;
    }
  });
  queue = run.catch(() => {});
  return run;
}
