import assert from "node:assert/strict";
import { test } from "node:test";
import type { ScheduleFile, ScheduleItem } from "./api.ts";
import { addDays, clock, currentSchedules, daysBetween, relDue, summary, weekOf } from "./due.ts";

const item = (due: string, done = false, title = "A1", path = "Fall 2026/Schedule.md"): ScheduleItem => ({
  id: "", path, term: "", line: 0, course: "CS451", title, due, time: "", start: "", done, doneDate: "", weight: "", weightRow: "",
});
const file = (path: string): ScheduleFile => ({ path, term: "", title: "", hash: "", courses: [] });

test("days across months and clock changes", () => {
  assert.equal(daysBetween("2026-10-31", "2026-11-02"), 2);
  assert.equal(daysBetween("2026-03-07", "2026-03-09"), 2);
  assert.equal(daysBetween("2026-11-03", "2026-11-01"), -2);
  assert.equal(addDays("2026-12-30", 3), "2027-01-02");
});

test("weekOf runs Monday to Sunday", () => {
  assert.deepEqual(weekOf("2026-11-03"), ["2026-11-02", "2026-11-03", "2026-11-04", "2026-11-05", "2026-11-06", "2026-11-07", "2026-11-08"]);
  assert.equal(weekOf("2026-11-08")[0], "2026-11-02");
  assert.equal(weekOf("2026-11-02")[6], "2026-11-08");
});

test("relDue", () => {
  const t = "2026-11-03";
  assert.equal(relDue("2026-11-01", t), "overdue");
  assert.equal(relDue(t, t), "today");
  assert.equal(relDue("2026-11-04", t), "tomorrow");
  assert.equal(relDue("2026-11-16", t), "in 13 days");
  assert.equal(relDue("2026-11-17", t), "in 2 weeks");
  assert.equal(relDue("2026-12-15", t), "in 6 weeks");
});

test("clock", () => {
  assert.equal(clock("19:00"), "7:00 pm");
  assert.equal(clock("00:05"), "12:05 am");
  assert.equal(clock("12:30"), "12:30 pm");
  assert.equal(clock("09:15"), "9:15 am");
});

test("summary", () => {
  const t = "2026-11-03";
  assert.equal(summary([], t), "Nothing left to hand in.");
  assert.equal(summary([item("2026-11-04"), item("2026-11-04"), item("2026-11-02", true)], t), "Nothing is due today. Two things are due tomorrow.");
  assert.equal(summary([item("2026-11-03"), item("2026-11-10", false, "Midterm")], t), "One thing is due today. Next is CS451 Midterm, in 7 days.");
  assert.equal(summary([item("2026-11-01"), item("2026-11-03"), item("2026-11-03")], t), "One thing is overdue. Two things are due today.");
  assert.equal(summary([item("")], t), "Nothing left to hand in.");
});

test("currentSchedules", () => {
  const fall = file("Fall 2026/Schedule.md");
  const winter = file("Winter 2027/Schedule.md");
  const items = [item("2026-09-20"), item("2026-12-15"), item("2027-01-12", false, "A1", winter.path), item("2027-04-10", false, "A1", winter.path)];
  assert.deepEqual(currentSchedules([fall, winter], items, "2026-11-03"), [fall, winter]);
  assert.deepEqual(currentSchedules([fall, winter], items, "2026-12-29"), [fall, winter]);
  assert.deepEqual(currentSchedules([fall, winter], items, "2027-02-01"), [winter]);
  assert.deepEqual(currentSchedules([fall, winter], items, "2027-08-01"), [winter]);
  assert.deepEqual(currentSchedules([fall, winter], [], "2027-08-01"), [fall, winter]);
  assert.deepEqual(currentSchedules([fall, winter], items.slice(0, 2), "2026-12-21"), [fall, winter], "no deadlines yet");
  assert.deepEqual(currentSchedules([], [], "2026-12-21"), []);
});
