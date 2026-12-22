// The schedule from /api/schedule, shared by every view that shows it.

import { api, type Schedule, type ScheduleItem } from "./api.ts";
import { live } from "./live.ts";
import { baseName } from "./paths.ts";

const store = live<Schedule>(api.schedule, (p) => baseName(p).toLowerCase() === "schedule.md");

/** The schedule, or null until it has loaded. */
export const useSchedule = store.use;

/** Whether the last load failed. */
export const useScheduleFailed = store.useFailed;

let queue: Promise<unknown> = Promise.resolve();

/**
 * Ticks an item on or off. It shows at once. Ticks are sent one at a time, each with the hash the
 * last one left, so quick ticks need not wait for a reload. A refusal reloads the schedule and is passed on.
 */
export function tick(it: ScheduleItem, done: boolean): Promise<void> {
  const put = (fn: (i: ScheduleItem) => ScheduleItem, hash?: string) => {
    const now = store.get();
    if (!now) return;
    store.set({
      schedules: hash ? now.schedules.map((f) => (f.path === it.path ? { ...f, hash } : f)) : now.schedules,
      items: now.items.map((i) => (i.id === it.id ? fn(i) : i)),
    });
  };
  put((i) => ({ ...i, done }));
  const run = queue.then(async () => {
    const hash = store.get()?.schedules.find((f) => f.path === it.path)?.hash ?? "";
    try {
      const res = await api.tickItem(it.id, done, hash);
      put(() => res.item, res.file.hash);
    } catch (e) {
      store.reload();
      throw e;
    }
  });
  queue = run.catch(() => {});
  return run;
}
