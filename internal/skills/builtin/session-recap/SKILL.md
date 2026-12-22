---
name: session-recap
description: Learning sessions and their recap. Open or resume one when a conversation turns into a run of questions to learn something, or when the user asks for a session. Keep its recap, a short digest the user skims later to remember what they learned. Built in.
---

# Learning sessions

A session holds one learning thread: the files it used and a recap of what the user learned. The user skims the recap later to remember. It is a memory aid, not a quiz, so answers are written in the open.

## Open, resume, close

- Open one when the conversation becomes a learning thread (a run of questions about a course, a deck or a topic), or when the user asks. Ordinary file work needs no session.
- Call `list_sessions` first. If one fits, `resume_session` with its name, which gives its recap to read before you go on. Otherwise `open_session` with a short title in the user's words (such as "CS451 questions"), the course code, and a `parent` when it belongs under a bigger session (a deck under the course's questions).
- While a session is open for your key, every file you read or change through the tools is recorded in it. You do nothing for that.
- `close_session` when the user is done with the thread. A closed session can be resumed.

## The recap

`Recap.md` in the session's folder. Write it as the conversation goes, with `edit_file`, whenever a point is worth keeping. Don't wait for the end: long conversations get compacted. Keep only the main points. Merge a follow-up into the entry it belongs to, and rewrite an entry when a later answer replaces it.

```markdown
# CS451 questions

## Graphs

### Does v always equal 1?

No. The values of all the nodes add up to 1, so each holds a share, such as 0.25 on four nodes.

{embed width=380}`pagerank-four-nodes.svg`

:::{callout:insight} What made it click
"The v's sum to 1" is about the total, not one node.
:::

Source: {link}`05 - Graphs, slide 47 <05 - Graphs.pdf#page=47>`
```

- `##` groups entries by topic. Each entry is a `###` heading: the question or topic in the user's words.
- Then the answer that landed, in a line or two.
- The diagram or worked example that helped, when there was one: an embed, a short worked example with real numbers, or a small table.
- `:::{callout:insight} What made it click` … `:::`, only when a misreading blocked them and one idea cleared it.
- `Source:` a link to the slide or page, such as `` {link}`05 - Graphs, slide 47 <05 - Graphs.pdf#page=47>` `` or `` {link}`Lectures#PageRank` ``.

Leave out repeated attempts at the same explanation, definitions they now use freely, and anything they did not ask about.

## Diagrams and working files

- Save a diagram in the session's folder and embed it. Write an SVG with `write_file`, such as `Sessions/CS451 questions/pagerank.svg`, then `` {embed}`pagerank.svg` ``. Upload a PNG over HTTP (skill vault-over-http). Or embed the slide itself: `` {embed}`05 - Graphs.pdf#page=47` ``.
- An SVG needs a `viewBox`, plain shapes and text, no scripts. The app shows it on a white card, so draw in dark ink.
- Park unfinished material in the session's folder too, such as a worked example or a draft note. When it becomes a real note, `move` it to its course folder. The session follows the move.

## Aliases

The session view lists its files under names and folders you choose, such as `Decks/Graphs deck` for `Fall 2026/CS451/Slides/05 - Graphs.pdf`. Set them with `set_aliases`. Group files by their part in the thread: Decks, Notes, Working material. The real files never move, and an alias changes nothing on disk.
