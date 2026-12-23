---
name: session-recap
description: Learning sessions and their recap. Open or resume one when a conversation turns into a run of questions to learn something, or when the user asks for a session. Keep its recap, a short digest the user skims later to remember what they learned. Load session-notes with it. Built in.
---

# Learning sessions

A session holds one learning thread: the files it used, notes with each question in full, and a recap the user skims later to remember. It is a memory aid, not a quiz, so answers are written in the open.

## Open, resume, close

- Open one when the conversation becomes a learning thread (a run of questions about a course, a deck or a topic), or when the user asks. Ordinary file work needs no session.
- Call `list_sessions` first. If one fits, `resume_session` with its name, which gives its recap and the questions in its notes to read before you go on. Otherwise `open_session` with a short title in the user's words (such as "CS451 questions"), the course code, and a `parent` when it belongs under a bigger session (a deck under the course's questions).
- While a session is open for your key, every file you read or change through the tools is recorded in it. You do nothing for that.
- `close_session` when the user is done with the thread. A closed session can be resumed.

## Two files

- `Notes.md` holds each question in full, with its boxes, diagrams and demos. The session-notes skill says how to write it.
- `Recap.md` is the short version: a line or two on each point, with a link to its question.

Write both as the conversation goes, with `edit_file`, whenever a point is worth keeping. Don't wait for the end: long conversations get compacted.

A session from before notes has only a recap. Create its `Notes.md` with `write_file`, starting `# <title>: notes`, when there is a question to put in it, and leave the old entries as they are.

## The recap

```markdown
# PageRank questions

## PageRank

### Rank moves along links
Each page splits its rank over its links, then adds up what came in. {link}`Question 1 <Notes#How does rank actually move between pages?>`

### A page nobody links to gets nothing
Damping gives every page a small share anyway. {link}`Question 2 <Notes#Why does page D drop to zero?>`
```

- `##` groups points by topic. Each point is a `###` heading that says what is true, not the question.
- Under it a line or two, and a link to the question by its title.
- Merge a follow-up into the point it belongs to, and rewrite a point when a later answer replaces it.
- When a misreading blocked them and one idea cleared it, say that idea in the line. It is what they will want back.

Leave out repeated attempts at the same explanation, definitions they now use freely, and anything they did not ask about.

## Artifacts

The session's folder itself holds only `Notes.md`, `Recap.md` and the server's `session.yaml`. Every other file you make for it goes in `artifacts/` there: demos, pictures and drafts. `write_file` makes the folder. Link to them with a path that starts `./artifacts/`. When a draft becomes a real note, `move` it to its course folder. The session follows the move.

In an older session, leave files that are already beside the notes where they are, unless the user asks.

## Aliases

The session view lists its files under names and folders you choose, such as `Decks/Graphs deck` for `Fall 2026/CS451/Slides/05 - Graphs.pdf`. Set them with `set_aliases`. Group files by their part in the thread: Decks, Notes, Working material. The real files never move, and an alias changes nothing on disk.
