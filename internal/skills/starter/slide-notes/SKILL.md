---
name: slide-notes
description: Rewrite a lecture slide deck into a study note, with each slide embedded from the PDF followed by teaching text, for a reader who never attended the lecture. Use when asked to write, rewrite or continue notes for a deck in a course's Slides folder, or to put notes in Rewritten notes.
---

# Rewriting a slide deck into a study note

The reader **did not attend the lecture**. They have the slides and nothing else. Supply the commentary that went with each slide and explain anything the slide assumes. Write for someone meeting the material for the first time.

## Reading the deck

Read each slide with `read_slide`: the deck's vault path and the PDF page, counting from 1. It gives the page count and an image of the page, as a screenshot would show it.

Most decks carry **notes under each slide**: the lecturer's written commentary, often explaining a diagram or adding a point the slide leaves implicit. A notes-page export puts the slide in the top third of a portrait page and the notes below it, so read them from the same image. Use them as the backbone of your text.

**Treat them as a guide, not a transcript.** They are not a record of what was said: they can be terse, stale, written for an earlier term, or at odds with the slide. Never attribute them as speech ("he said", "in class he explained"). If a note contradicts the slide or looks out of date, trust the slide and say nothing about it. If a note is cryptic, explain the idea in your own words.

## Embedding slides

Embed each slide straight from the PDF. Never extract slide images:

```markdown
{embed}`05 - Graphs.pdf#page=7`
```

**The printed slide number drifts from the PDF page number.** A hidden slide is left out of the export but still counted in the corner numbering, so the deck runs printed = PDF, then PDF + 1, and so on. Always use the PDF page number, the one `read_slide` takes, and compare the printed number in its image now and then before trusting a whole run.

## The format

A topic header, then for each slide: the embed, the deck's note as a blockquote, then your explanation as plain text.

```markdown
# Why one machine isn't enough

{embed}`02 - MapReduce.pdf#page=3`

> Reading 1 TB off a single drive at 100 MB/s takes about 3 hours.

The slide's point is that the bottleneck is the disk, not the processor...

{embed}`02 - MapReduce.pdf#page=4`

Spreading the same terabyte over 100 drives cuts that to under two minutes...
```

The blockquote is **only** for material from the deck's notes. The test: **can the reader see it in the embedded slide?** If yes, it is slide content: explain it, never quote it back. Smaller lines printed on a slide are slide content, not notes. Your own explanation is never in a blockquote, so the reader can always tell the two apart. A slide with no note has no blockquote. Don't invent one.

Rules:

- **No header per slide.** Headers mark a change of topic, roughly one every 5 to 15 slides.
- **No table of contents, summary table or "what this deck covers" preamble.** Start with the first topic header.
- **No scaffolding sentences.** Never write "you should know this", "this is important for the exam", "in summary", or a restatement of the slide. If a paragraph would only repeat the slide, write nothing under it.
- **Skip joke slides, dividers and title cards** silently.
- Keep the note **shorter than the deck feels**. Density beats coverage.

## What to write under a slide

Only what helps the reader understand that slide:

- The gap the slide assumes: a term used without definition, a step skipped between two slides, why this idea follows from the last.
- **Expand every acronym and piece of jargon on first use**, such as `HDFS (Hadoop Distributed File System)`, then use the short form. The same goes for notation and maths terms. The reader's maths is rusty, so define a term rather than rely on it.
- A small concrete example where the slide is abstract. A three-row table beats a paragraph.

Nothing else: no tangents, history, tooling trivia, vendor comparisons or asides. Extra words are the main failure, worse than a thin note. When unsure whether a sentence helps, cut it.

## Formatting worth using

Sparingly, never as decoration:

- `> ` blockquote: the deck's notes, as above. The one required convention.
- Tables: comparisons the slides draw in prose.
- `` {embed width=600}`05 - Graphs.pdf#page=7` ``: a narrower slide where it renders too large.
- `:::{callout:note fold=closed} Title` … `:::`: a collapsed callout for a definition or derivation that would interrupt the flow. Rarely.
- LaTeX: `` {math}`x` `` for a variable or short expression in running text, a ` ```{math} ` block for a standalone equation.

## Where it goes

- One note per deck, in the course's `Rewritten notes/`, named for the deck: `05 - Graphs.md`.
- Where a slide matches something the reader implemented, point at their own code instead of inventing an example.
- Where a run of slides is not testable according to the course's prep hub, say so once at the topic header in a short italic line and keep the text minimal.
- To cite a slide elsewhere, link it as `` {link}`slide 7 <05 - Graphs.pdf#page=7>` ``. Not under its own embed.

## A long deck

Decks run 90 to 135 slides. Do one topic section at a time and save as you go. Tell the user which slides are done so they can read ahead while you continue.
