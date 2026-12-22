---
name: schedule-and-calendar
description: Start, read and update a Schedule.md (a block per course with its links, grade weights and deadlines) and keep the user's calendar in step with it. Use when asked what is due, to set up a schedule, to add, move or tick off a deadline, or to sync the calendar.
---

# Schedule and calendar

A schedule is a file named `Schedule.md` in any folder, such as `Fall 2026/Schedule.md`. There can be several. The server reads each into items you can query and change without touching the rest of the file, and the dashboard shows every one that is not over.

## Format

Each course is a block, and the dashboard reads only what is in these blocks:

````
:::{schedule:course code=CS451} Data-Intensive Distributed Computing
```{schedule:info}
link: Learn | https://learn.uwaterloo.ca/d2l/home/1234
link: Lectures | CS451/Lectures
weight: Assignments | 50%
weight: Midterm | 20%
weight: Final exam | 30%
```

- Lectures: Tue/Thu 10:00-11:20, MC 2066
- Office hours: Wed 14:00-15:00, DC 2314

- [x] A1 MapReduce {due}`2026-10-05` {weight}`Assignments` {done}`2026-10-05`
- [ ] Midterm {due}`2026-11-10` {time}`19:00` {weight}`Midterm`
:::
````

- `code=` is the course code, letters, digits and `-` with no spaces. The text after the braces is the course name. A block goes at the top level of the note, never inside a list, quote or other block, and each code appears once per file.
- The `{schedule:info}` block holds `link:` and `weight:` lines, each split by `|`. A link goes to a web address starting `https://` or to a note in the vault. A weight line is a row of the grade weights and its share, such as `3 * 10%`. A course has at most one info block.
- Deadlines are task lines in the block:
  - `` {due}`2026-10-26` `` is the due date and `` {start}`2026-10-20` `` the start date.
  - `` {time}`19:00` `` gives a time, on a 24-hour clock.
  - `` {weight}`Assignments` `` names the weight row the deadline counts toward. Write the row exactly as its weight line does. Leave it off a deadline that is not graded.
  - Done is `[x]` with `` {done}`2026-10-05` ``, the day it was finished.
  - Write the calls in the order start, due, time, weight, done.
- Anything else in the block, such as lecture times, office hours and the late policy, shows on the course's dashboard card as written.
- A ` ```{schedule:list} ` block at the top shows the open deadlines as a list. Leave it alone.

A mistake in a block, such as a weight that names no row or a course inside a list, is refused when you write it, with a message saying what to write instead.

## Starting one

1. Get the course outlines: ask the user for them, or `search` the vault. Ask which folder it is for if that is not clear.
2. Create `Schedule.md` there with `write_file`: a `# Title`, then a block per course in the format above, with its links, weights, lecture times and policies.
3. Add each deadline the outline gives a date for, with the weight row it counts toward. Never guess a date. List the ones with no date as plain text in the block.
4. Check it with `query_schedule`, then tell the user what you left out or were unsure of, and offer to sync the calendar.

## Reading it

- `query_schedule` lists items by date range (`from`, `to`), `course` and `status` (`open` or `done`). Add `courses: true` for each course's links, weight rows and notes.
- It also returns each schedule's `hash`. Pass that as `baseHash` when you change the schedule.

## Changing it

- `add_schedule_item` adds a deadline to its course in date order. Give `weight` when it counts toward the grade.
- `update_schedule_item` changes an item's title, dates, time or weight row, or ticks it off. Done items get today's date unless you give one.
- Each change edits only that item's line and returns the new hash for the next change.
- On a conflict, call `query_schedule` again and retry with the new hash.
- For anything else, such as links, weights or a new course, read the file and use `edit_file` on the lines you mean to change.
- A schedule written before course blocks has `## CS451 - Name` headings and a weight table instead. The dashboard shows none of it. When you meet one, offer to convert it: each heading becomes a block, links and the table become the info block, and each deadline gets the `{weight}` of the row it counts toward. Ask the user when a deadline's row is not clear.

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
