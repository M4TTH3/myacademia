---
name: schedule-and-calendar
description: Read and update the term's Schedule.md (deadlines, course details, grade weights) and keep the user's calendar in step with it. Use when asked what is due, to add or tick off a deadline, or to sync the calendar.
---

# Schedule and calendar

Each term has one `Schedule.md` in its folder, such as `Fall 2026/Schedule.md`. The user writes it. Change it in place and keep its format.

## Format

- A heading per course: `## CS451 - Data-Intensive Distributed Computing`. Under it, a list of links, lecture times, office hours and the late policy.
- Deadlines are task lines under their course:
  - `- [ ] A3 Inverted Index 📅 2026-10-26` is due that day.
  - `⏰ 19:00` after the date gives a time.
  - Done is `- [x] A1 MapReduce 📅 2026-10-05 ✅ 2026-10-05`, with the day it was finished.
- A grade-weight table per course, with columns Item and Weight.
- A `tasks` code block at the top is a query the app shows as a list. Leave it alone.

## Changing it

- Read the file, then change only the lines you mean to, with `edit_file`.
- To mark a deadline done, tick the box and add `✅` with today's date.
- Add a new deadline under its course, in date order.
- Don't reformat lines you did not change.

## Syncing the calendar

The server never holds calendar credentials. Make calendar changes through your own calendar connector.

1. Read the schedule and list the open deadlines with their dates and times.
2. Read the user's calendar events for the term.
3. Create an event for each deadline that has none, named `COURSE: item`, such as `CS451: A3 Inverted Index`. Move events whose deadline moved, and delete events whose deadline was removed from the schedule. Ticking a deadline off keeps its event.
4. Tell the user in a line or two what changed.
