# MyAcademia plan

A self-hosted, single-user study vault on the web. Plain markdown files and course materials, a clean reader that works on a phone, and a first-class door for Claude (MCP + skills). Its one unusual feature is the **learning session**: it turns a long, messy Q&A thread into a short digest you can skim to remember what you learned.

Status: approved 2026-12-19, then trimmed the same day after your feedback (simplicity over functionality). Features only. Implementation choices are left to the build.

---

## 1. What I found in how you study

From the vault (92 notes, 151 PDFs, 1,392 PNGs, 525 MB), the prompts of 22 Claude study sessions, and the feedback notes Claude saved from them.

- **Layout.** `TERM/COURSE/` holding `Lectures.md`, `Q&A.md`, a prep hub, `Rewritten Notes/`, `Slides/`. One `Schedule.md` per term.
- **Schedule.** Task lines with `📅` due and `✅` done dates, a header per course (links, office hours, late policy) and a grade-weight table. Calendar import was done by asking Claude.
- **The loop.** Slides land in Downloads and Claude files them. Claude writes a study note (slide, the lecturer's note, teaching text). You read it and fire short questions, often dozens in a row, and the answers are compressed into `Q.`/`A.` entries. Before an exam come a prep hub with scope checklists, practice problems with collapsed answers and a print-fit cheat sheet.
- **Sessions already matter.** A long-lived "Questions" session per course, a child session per deck, and requests to nest them.
- **Recurring friction.**
  - Preferences restated over and over (concise: 7 times, valid LaTeX: 5 times) because they live in one machine's memory.
  - Long threads hit context compaction, and the early questions survive only as a summary.
  - About half of a Q&A note is material you have since understood, with no way to mark it.
  - 1,295 of the 1,392 PNGs are slide pages, extracted only so a note can embed them.
  - Nothing is readable or downloadable from a phone.

## 2. What the research says

Background only. Asking follow-up questions until you understand is the AI study habit the evidence supports best, and that is the habit this app is built around.

- **Self-testing and spacing are the two best-supported techniques.** Rereading, highlighting and summarizing are rated low ([Dunlosky et al. 2013](https://pubmed.ncbi.nlm.nih.gov/26173288/)).
- **Fluent material feels like learning when it isn't.** Learners rate the smoother method as better even when they score worse with it ([Kornell & Bjork 2008](https://bjorklab.psych.ucla.edu/wp-content/uploads/sites/13/2016/07/Kornell_Bjork_2008_PsychScience.pdf), [Deslauriers et al. 2019](https://pubmed.ncbi.nlm.nih.gov/31484770/)).
- **With AI, what matters is who does the thinking.** Asking for explanations helped and having the AI produce solutions hurt ([Lehmann et al. 2024](https://arxiv.org/abs/2409.09047), [Shen & Tamkin 2026](https://www.anthropic.com/research/AI-assistance-coding-skills)). Students given plain GPT-4 did better on practice and worse on the later unaided exam ([Bastani et al. 2025](https://papers.ssrn.com/abstract=4895486)).
- **Forced Socratic questioning is not the fix.** It broke even at best, and learners disengaged ([Deffarges et al. 2026](https://www.media.mit.edu/publications/socrates-went-nuclear-comparing-interaction-strategies-for-ai-systems-in-a-learning-context-using-brain-sensing/)).
- **The shape of a review schedule barely matters.** Expanding and equal intervals retain about the same, so a fixed ladder is enough ([Karpicke & Roediger 2007](https://www.gwern.net/doc/psychology/spaced-repetition/2007-karpicke.pdf), [Cepeda et al. 2008](https://pubmed.ncbi.nlm.nih.gov/19076480/)).
- **Errors corrected with an explanation stick**, confident ones most of all ([Metcalfe 2017](https://pubmed.ncbi.nlm.nih.gov/27648988/)).
- **Showing people how much they offload changes behaviour. Rewards do not.** ([Maier et al. 2026](https://arxiv.org/abs/2609.20143)).

What the app takes from this, and what it leaves:

- **Kept.** Claude answers directly, with no Socratic mode. A recap entry can keep the insight that made something click.
- **Dropped.** The research also points to self-testing: hidden answers, a recalled mark, a review ladder. You do not want quiz-style features. The app is a notebook plus sessions that digest what you learned, so none of that is built or planned.

## 3. Principles

1. **Simplicity over functionality.** Build what you asked for and little else. Each screen shows a few things. Ideas that are mine, not yours, wait under Later.
2. **Files are the truth.** Markdown in ordinary folders. SQLite is a rebuildable index plus a little server state. Zip the data directory and you have everything.
3. **Read first.** Notes open in read mode. Editing is a deliberate toggle.
4. **Claude is a first-class user.** Anything the UI can do, an agent can do with an API key, and the server records what agents touch.
5. **Few concepts.** Files, schedule, sessions, skills. No plugin system, graph view or canvas.
6. **Obsidian-flavoured markdown**, the syntax you and your skills already write. The app starts empty for the new term, and old notes can be brought over later without changes.

---

## 4. Features

### 4.1 Files

- Tree browser. Create, rename, move, delete (to a trash folder).
- Upload by drag-and-drop or file picker, several at once, from a phone too.
- Download one file, a folder as `.zip`, or the whole vault as a backup `.zip`.
- Viewers for markdown, PDF (with links that open at a page), images, SVG, and HTML in a sandbox (cheat sheets). Other types download.
- Full-text and filename search, plus a quick switcher (Ctrl/Cmd-K).
- Markdown as you write it today: `[[wikilinks]]`, `![[embeds|width]]`, callouts including collapsed ones, task lines with dates, inline and display LaTeX, code highlighting, tables.
- **Slide embeds.** `![[deck.pdf#page=7]]` shows that page in the note. No more extracting PNGs.
- Outline and backlinks per note. A print stylesheet for cheat sheets.

### 4.2 Editing and safety

- Read mode by default. An Edit toggle opens a markdown source editor. Pasting or dropping an image uploads it and inserts the embed.
- Task checkboxes can be ticked in read mode.
- Every file has a revision, and saves are conditional on it, so you and an agent can never silently overwrite each other.
- A short lease while you have a file in edit mode: an agent is told the file is busy, and the UI shows when Claude is writing to the file you have open.
- Live refresh: a note updates in front of you as Claude writes it.

### 4.3 History (jj)

- The vault is a jj repository. The server commits on a timer (`--sync-interval`) when something changed, with a message naming who changed it (web, key name, session).
- Checkpoint on demand with your own message.
- Per-file history: view an old version, diff, restore.

### 4.4 Sign-in and API keys

- One user. Username and password come from environment variables.
- API keys are created in Settings while signed in: named, shown once, stored hashed, revocable, with last-used time and an optional read-only flag.
- Hard rules are in section 6.

### 4.5 Claude integration

- One HTTPS endpoint (MCP over Streamable HTTP) with a bearer API key, used from Claude desktop. Because the server is public, the same endpoint could be added as a claude.ai connector later. That is not a goal for now.
- A small tool set:
  - **Files:** list, read, search, write, edit, move, delete.
  - **Slides:** read a PDF page as text plus image, so Claude can see a slide as it does now.
  - **Schedule:** query, update, list changes.
  - **Sessions:** start, resume, update the recap, set aliases, end.
  - **History:** checkpoint.
  - **Status:** what changed since this key was last here.
- A second door for bulk and binary work: the same key over plain HTTP, so Claude can `curl` slides out of Downloads, upload images or pull a zip. A skill teaches this.
- **Skills are served by the server**, so any machine you run Claude on gets the same ones with nothing to install. Fallback: a tool that returns a skill's text.
- **Staleness.** Each new Claude session is told at connect time when the schedule has changes the calendar has not seen, and the status tool repeats it on request.

### 4.6 Skills directory

- `Skills/` in the vault, one folder per skill. List, read, edit and create them in the UI.
- Starter set, kept small:
  - `using-the-vault`: layout, tools, link and LaTeX conventions.
  - `session-recap`: protected, see 4.8.
  - `slide-notes`: yours, ported to slide embeds.
  - `schedule-and-calendar`: reading and updating the schedule, and the calendar sync routine.
  - `how-i-learn`: your standing preferences and background, loaded by every agent.
- Your other formats (Q&A notes, prep hubs, practice problems, cheat sheets) become skills whenever you add them. A skill is only a markdown file.
- **Protected skill.** Created at startup if missing. Cannot be deleted or saved empty. You can edit it freely and reset it to the default.

### 4.7 Schedule and calendar

- The schedule stays a markdown file you write, in today's format. The server parses it into items you can query: course, title, due date and time, start date, done, weight.
- Agent tools query by date range, course or status, and add, update or complete an item by editing its line in place.
- **Change feed.** Each sync target (for example `google-calendar`) has a cursor. The server reports what changed since that target last synced and remembers which calendar event each item maps to. Claude makes the calendar edits through its own connector, so the server never holds Google credentials.

### 4.8 Learning sessions

- A session has a title, an optional course, an optional parent (sessions nest), a status, a list of touched files and one recap note. It is stored as plain files in the vault.
- **Starting one.** Claude opens a session when it judges the conversation has become a learning thread, or when you ask for one. It can resume an existing session by name. A conversation with no session is just ordinary file work.
- **Touch tracking is automatic.** Once a session is open, every read or write the agent makes is recorded by the server. Edits you make in the web UI can be attached too.
- **Session view.** The touched files appear under pseudonames and pseudo-folders that you or the agent choose. They work like symlinks: the real files never move, and renaming an alias changes nothing on disk.
- **Recap note.** A short digest of the conversation, written so you can skim it later and remember what you learned. It is not a quiz: answers are shown in the open. The agent evolves it as the conversation goes and keeps only the main points. An entry holds:
  - the question or topic, in your words
  - the answer, compressed to a line or two
  - the diagram or worked example that helped, when there was one
  - the insight that made it click, when there was one
  - a link to the source slide or page.
- **Diagrams** are ordinary embeds. Claude saves an image or SVG into the session and embeds it, or embeds the slide page itself.
- **Saved as it goes.** Claude writes to the recap during the conversation, through the same tools, whenever something is worth keeping. It can also park intermediate material in the session (a worked example, a half-finished note) before it becomes a real note.
- The sidebar lists sessions, nested, most recent first. Every file shows which sessions touched it.

### 4.9 Dashboard

Three things, all read from the schedule file and the sessions:

- **What is due.** A toggle between two views, remembered on each device: the week, day by day, or one list of everything not yet done across all courses, soonest first. The list is the task query at the top of your `Schedule.md` today, and shows what to finish in which order.
- **Course overview.** The full structure of every course side by side, as in your `Schedule.md` today: links and office hours, every graded item with its due date and whether it is done, and the grade weights.
- **Recent sessions.**

### 4.10 Later, only if you ask

Not built. Each is an idea of mine, parked for simplicity.

- **Inbox.** A drop folder for uploads from any device, filed later.
- **Ask later.** Jot a question from the reader for Claude to answer when it next connects.
- **Glossary.** Terms defined in sessions, collected per course.
- **Grades.** Marks entered against the weight tables.
- **Calendar feed.** A read-only URL any calendar app can subscribe to.
- **Live push** of schedule changes into a running Claude session.
- **Question trail.** A Claude-side add-on that saves the plain list of questions you asked.

### Not in scope

Multiple users, a chat box inside the app (Claude stays the client), real-time co-editing, offline mode, Excalidraw editing, rendering PPTX. Quiz or flashcard-style review of any kind: hidden answers, recall tracking, review schedules.

Left out on purpose, because the evidence is against them: a one-click "summarize" button, a highlighter, streaks, and a forced Socratic mode.

---

## 5. UI direction

- **Sidebar:** Dashboard, Files (tree), Sessions (nested), Skills, Settings. Search at the top. It collapses fully.
- **Quiet and modern.** One typeface throughout, Geist, with Geist Mono for code. A neutral graphite interface with soft corners and thin borders, and almost no chrome in read mode.
- **Colour belongs to the courses.** Each course gets a colour, used for its dot in the sidebar, the week and the course overview. The interface itself stays neutral.
- **Source beside note.** A slide link opens the PDF at that page in a side panel on desktop, full screen on a phone.
- **Lecturer versus Claude.** The lecturer's notes (blockquotes) and Claude's explanation stay visibly distinct, as in your notes today.
- **Phone is for reading.** On a small screen, browsing, reading notes and slides, and downloading files come first. Editing on a phone is not a priority for now.
- Light and dark themes.
- **Designed before built.** The prototype in `design/prototype.html` was agreed on 2026-12-19 and is the reference for the real UI: its colours, type, spacing and page layouts.

---

## 6. Security rules

- The password is read from the environment only. It is never written to disk, logs, error messages, API responses, the vault, jj history or backups.
- Request logging never records credentials, keys, cookies or sign-in request bodies.
- API keys are random, shown once, stored only as a hash, and kept outside the vault.
- Sign-in is rate limited. Cookies are HTTP-only and secure. State-changing requests are protected against cross-site forgery.
- File operations cannot leave the vault directory.
- HTML and SVG from the vault are served sandboxed, so a note cannot act on your session.
- **Standing test.** Start the server with canary credentials, exercise every feature, then search the logs, database, vault, history and a backup zip for the canary. It must not appear.

---

## 7. Architecture at a glance

- **One Go binary** serves the prebuilt frontend, the JSON API, the MCP endpoint and sign-in. It takes a frontend directory, a data directory, a sync interval and a listen address. Username and password come from the environment.
- **Data directory, two parts.**
  - `vault/` is the jj repository: notes, course materials, `Skills/`, `Sessions/`. Anything you would miss lives here, including session recaps.
  - `state/` is SQLite: search and link index, parsed schedule, API-key hashes, edit leases, sync cursors. It sits outside the vault, so it never enters history or backups, and everything in it except keys and cursors can be rebuilt from the files.
- **Docker image:** the binary, jj, and a PDF tool for page text and page images.
- **Frontend:** built separately and handed to the server as a directory. React, a plain-source markdown editor, an in-browser PDF viewer.
- **TLS** comes from a reverse proxy in front of the container.

---

## 8. Build order

Opus builds each milestone in its own session. Each one is reviewed against this plan before the next starts: read the diff, run the app, check the UI in a browser, run the canary test. The review is done in Opus too (Fable reviewed milestone 1 only). The UI mockups are finished: see `design/prototype.html`. Test data is a small sample vault written in your note formats. Nothing is copied from Obsidian.

1. **Skeleton.** Server, config, Docker, sign-in, API keys, the security rules and the canary test.
2. **Vault core.** File API, revisions, uploads, downloads and zips, index and search, jj commits and history.
3. **Reader and editor.** UI mockups first, then the shell, markdown rendering, viewers, slide embeds, edit mode, live refresh, mobile.
4. **Claude door.** MCP tools, the HTTP door, served skills, the starter skills. Used for real from here on.
5. **Schedule.** Parser, queries, dashboard with the course overview, change feed, calendar routine.
6. **Sessions.** Touch tracking, aliases, recap note and protected skill, session UI.
7. **Polish.** A full security pass, a phone pass, and anything from Later that you ask for.

---

## 9. Decisions

Settled 2026-12-19.

1. **Hosting.** Your own server, public over HTTPS, with rate-limited sign-in.
2. **Who uses it.** Claude desktop is the only agent client. The phone is for viewing and downloading files and notes.
3. **Saving during a conversation.** Claude saves to the site itself when it is useful. No background capture of prompts.
4. **How sessions start.** Claude creates one when it judges it fits, or when you ask.
5. **Migration.** None. The app starts empty for the new term.
6. **Simplicity over functionality.** Inbox, glossary and the other extras moved to Later (4.10). Quiz-style review is dropped entirely.
7. **Recaps are not quizzes.** Answers are shown in the open. A recap is a digest with the diagrams that helped.
8. **Look.** Geist and the graphite palette, as in the prototype.
9. **Models.** Opus for everything from here on, building and reviewing. Fable is no longer used.

---

## 10. Build notes

For the implementer. Checked against docs and releases on 2026-12-19. Re-check at build time.

- **jj.** Raise `snapshot.max-new-file-size`: the 1 MiB default silently leaves larger new files unversioned. Run every mutating jj command behind one lock, because overlapping commits diverge. Skip the commit when nothing changed. Use a non-colocated repository.
- **MCP.** Use the official Go SDK in stateless Streamable HTTP mode with its bearer-token middleware. Server instructions are cut at 4,096 characters. Tool search matches the start of a description, so lead with the key terms. Results over about 25,000 tokens are truncated, so reads paginate.
- **Served skills** use the MCP skills extension, which is beta in the Go SDK. Keep the fallback tool.
- **Writes.** Every read returns the content hash and every write must send the hash it was based on. Use a hash, not a counter, because a jj restore also changes files.
- **Markdown.** One custom parser plugin covers `![[embed|width]]`, wikilinks resolved by file name as Obsidian does, and task dates. The editor is plain source, so files stay byte-exact for agents.
- **SQLite.** A pure-Go driver keeps the build free of cgo and has full-text search built in.