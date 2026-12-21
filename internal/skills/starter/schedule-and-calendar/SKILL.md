---
name: schedule-and-calendar
description: Read and update the term's Schedule.md (deadlines, course details, grade weights) and keep the user's calendar in step with it. Use when asked what is due, to add, move or tick off a deadline, or to sync the calendar.
---

# Schedule and calendar

Each term has one `Schedule.md` in its folder, such as `Fall 2026/Schedule.md`. The user writes it. The server reads it into items you can query and change without touching the rest of the file.

## Format

- A heading per course: `## CS451 - Data-Intensive Distributed Computing`. Under it, a list of links, lecture times, office hours and the late policy.
- Deadlines are task lines under their course:
  - ``- [ ] A3 Inverted Index {due}`2026-10-26` `` is due that day.
  - `` {time}`19:00` `` after the date gives a time, on a 24-hour clock.
  - Done is ``- [x] A1 MapReduce {due}`2026-10-05` {done}`2026-10-05` ``, with the day it was finished.
- A grade-weight table per course, with columns Item and Weight. Each item shows the weight of the row it matches.
- A ` ```{schedule:list} ` block at the top shows the open deadlines as a list. Leave it alone.

## Reading it

- `query_schedule` lists items by date range (`from`, `to`), `course` and `status` (`open` or `done`). Add `courses: true` for the links, details and weights.
- It also returns each schedule's `hash`. Pass that as `baseHash` when you change the schedule.

## Changing it

- `add_schedule_item` adds a deadline under its course in date order.
- `update_schedule_item` changes an item's title, dates or time, or ticks it off. Done items get today's date unless you give one.
- Each change edits only that item's line and returns the new hash for the next change.
- On a conflict, call `query_schedule` again and retry with the new hash.
- For anything else, such as course details or the weight table, read the file and use `edit_file` on the lines you mean to change.

## Syncing the calendar

The server never holds calendar credentials. Make calendar changes through your own calendar connector. The server remembers what each calendar has seen and which event belongs to each item. Use one target name per calendar, such as `google-calendar`.

1. Call `schedule_changes` with the target. It lists items added, changed or removed since the last sync, with the event id you recorded for each, and a `cursor`.
2. For each change:
   - added: create an event named `COURSE: item`, such as `CS451: A3 Inverted Index`, on the due date, at its time if it has one. On the first sync, search for an event with that name first and reuse it.
   - changed: move or rename the event. A done item keeps its event.
   - removed: delete the event.
3. Call `record_schedule_sync` with the target, the `cursor` from step 1 and `events`: item id to event id for each event you created or kept, and `""` for each one you deleted. Changes made after step 1 stay for the next sync.
4. Tell the user in a line or two what changed.

When the server's instructions say a calendar is behind, offer to sync it.
