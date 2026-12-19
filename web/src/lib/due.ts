// What is due, worded as the dashboard shows it. Dates are YYYY-MM-DD in local time.

import type { ScheduleFile, ScheduleItem } from "./api.ts";

/** A date as YYYY-MM-DD, in local time. */
export function ymd(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** A YYYY-MM-DD date as a local Date at midnight. */
export function dateOf(s: string): Date {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
}

const dayNumber = (s: string) => {
  const [y, m, d] = s.split("-").map(Number);
  return Date.UTC(y, m - 1, d) / 864e5;
};

/** Whole days from a to b. */
export function daysBetween(a: string, b: string): number {
  return dayNumber(b) - dayNumber(a);
}

export function addDays(s: string, n: number): string {
  const d = dateOf(s);
  d.setDate(d.getDate() + n);
  return ymd(d);
}

/** Monday to Sunday of the week holding today. */
export function weekOf(today: string): string[] {
  const back = (dateOf(today).getDay() + 6) % 7;
  return Array.from({ length: 7 }, (_, i) => addDays(today, i - back));
}

/** "overdue", "today", "tomorrow", "in 5 days" or "in 3 weeks". */
export function relDue(due: string, today: string): string {
  const days = daysBetween(today, due);
  if (days < 0) return "overdue";
  if (days === 0) return "today";
  if (days === 1) return "tomorrow";
  if (days < 14) return `in ${days} days`;
  return `in ${Math.round(days / 7)} weeks`;
}

/** "19:00" as "7:00 pm". */
export function clock(t: string): string {
  const [h, m] = t.split(":").map(Number);
  return `${h % 12 || 12}:${String(m).padStart(2, "0")} ${h < 12 ? "am" : "pm"}`;
}

const words = ["Nothing", "One thing", "Two things", "Three things", "Four things", "Five things", "Six things",
  "Seven things", "Eight things", "Nine things", "Ten things"];
const things = (n: number) => words[n] ?? `${n} things`;
const are = (n: number) => (n > 1 ? "are" : "is");

/** The line under the date: what is overdue, due today and due tomorrow, or what is next. */
export function summary(items: ScheduleItem[], today: string): string {
  const open = items.filter((i) => !i.done && i.due);
  if (open.length === 0) return "Nothing left to hand in.";
  const on = (d: number) => open.filter((i) => daysBetween(today, i.due) === d).length;
  const late = open.filter((i) => i.due < today).length;
  const now = on(0);
  const soon = on(1);
  const out: string[] = [];
  if (late) out.push(`${things(late)} ${are(late)} overdue.`);
  out.push(`${things(now)} ${are(now)} due today.`);
  if (soon) out.push(`${things(soon)} ${are(soon)} due tomorrow.`);
  else {
    const next = open.find((i) => i.due > addDays(today, 1));
    if (next) out.push(`Next is ${next.course ? next.course + " " : ""}${next.title}, ${relDue(next.due, today)}.`);
  }
  return out.join(" ");
}

/**
 * The schedules for now: those whose deadlines, give or take two weeks, span today.
 * With none, the one with the latest deadline. Schedules without dates count only when no schedule has any.
 */
export function currentSchedules(files: ScheduleFile[], items: ScheduleItem[], today: string): ScheduleFile[] {
  const span = new Map<string, [string, string]>();
  for (const i of items) {
    if (!i.due) continue;
    const s = span.get(i.path);
    if (!s) span.set(i.path, [i.due, i.due]);
    else {
      if (i.due < s[0]) s[0] = i.due;
      if (i.due > s[1]) s[1] = i.due;
    }
  }
  if (span.size === 0) return files;
  const now = files.filter((f) => {
    const s = span.get(f.path);
    return s && addDays(s[0], -14) <= today && today <= addDays(s[1], 14);
  });
  if (now.length) return now;
  let latest: ScheduleFile | undefined;
  for (const f of files) {
    const s = span.get(f.path);
    if (s && (!latest || s[1] > span.get(latest.path)![1])) latest = f;
  }
  return latest ? [latest] : [];
}
