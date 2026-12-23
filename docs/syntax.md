# Note syntax

Notes are [CommonMark](https://commonmark.org) with GitHub's tables,
strikethrough and `- [ ]` task lists, YAML front matter, and `<br>` for a
line break in a table cell. A single line break is a break, and a bare URL
starting `http://`, `https://` or `ftp://` is a link. Other raw HTML shows
as text, and reference links (`[text][ref]` with a `[ref]: url` line) are
not read.

Anything more is a plugin call. The syntax is strict on purpose: a call
names its plugin, so the app never has to guess what `$`, `[[` or `>` mean,
and nothing inside a call needs escaping.

## Calls

A call is `{name}` or `{name:command}`, with optional `key=value`
settings: `{embed width=400}`. Names, commands and keys are lower-case
letters, digits and `-`, starting with a letter. A value has no spaces,
quotes or `=`. It comes in three forms.

**Inline**, before a code span. The body is the code span's text, never
markdown. To put a backtick in it, wrap it in more backticks.

```markdown
See {link}`Lectures#PageRank`, where {math}`d = 0.85`.
A body with a backtick: {math}`` a`b ``
```

**A fenced block** whose info string is the call. The body is the block's
text as written. Text after the braces is the block's argument.

````markdown
```{math}
PR(v) = \frac{1 - d}{N} + d \sum_{u \to v} \frac{PR(u)}{\operatorname{out}(u)}
```
````

**A container** for markdown: three or more colons before the call, the
argument after it, and a line of at least as many colons to end it.
Containers nest, up to 20 deep, and a fence inside one is never mistaken
for its end. A fence or container opened in a list item or quote ends
with it.

```markdown
:::{callout:note} Distance update
A node's distance after round {math}`k` is its smallest neighbour's plus one.
:::
```

`\{` is a plain brace, so `\{link}` followed by a code span is text and code.

## Plugins

| Call | Form | |
|---|---|---|
| `` {link}`Note` `` | inline | a link by file name. `Note#Heading` goes to a heading, `#Heading` to one in this note, and `shown text <Note#Heading>` shows other words |
| `` {embed}`deck.pdf#page=7` `` | inline | shows a file: a slide, an image, a note or a web page. `width=` and `height=` set its size in pixels, and `alt text <diagram.png>` gives an image alt text |
| `` {demo}`damping.html` `` | inline | runs an HTML file with its scripts, sealed off. See [Demos](#demos) |
| `` {math}`x^2` `` | inline | LaTeX in the line. `{math:display}` shows it as a display |
| ` ```{math} ` | block | a standalone equation |
| `:::{callout:kind} Title` | container | a callout. Any word names its kind, such as `note`, `tip`, `warning` or `insight`. `fold=closed` starts it collapsed, `fold=open` makes it collapsible |
| `:::{question} Title` | container | a numbered question with its answer in boxes. See [Questions](#questions) |
| `:::{box}` | container | one idea of a question's answer |
| ` ```{diagram} Label ` | block | a drawing in the app's colours. See [Diagrams](#diagrams) |
| `:::{steps}` | container | a diagram the reader steps through, with a `:::{step} Title` for each step. See [Steps](#steps) |
| `` {due}`2026-10-26` `` | inline | a task's due date. `{start}` and `{done}` take a date too |
| `` {time}`16:00` `` | inline | a task's time, on a 24-hour clock |
| ` ```{schedule:list} ` | block | deadlines from the schedules, ticked like on the dashboard |
| `:::{schedule:course code=CS451} Name` | container | a course in a `Schedule.md`, around its info and deadlines |
| ` ```{schedule:info} ` | block | a course's `link:` and `weight:` lines |
| `` {weight}`Assignments` `` | inline | the weight row a deadline counts toward |

Links and embeds resolve like file names: case is ignored, `.md` is
optional, and `Lectures` matches any file whose path ends with it. A path
starting `./` or `../` is relative to the note. Among several matches an
exact vault path wins, then one in the note's folder, then the shortest
path.

A `schedule:list` block takes `field: value` lines, each optional:

```{schedule:list}
term: Fall 2026
course: CS451
status: open
from: 2026-10-01
to: 2026-12-31
limit: 10
```

`status` is `open` (the default), `done` or `all`. `from` and `to` keep
items due in that range. `limit` is 1 to 100, and 100 when left out.

A course in a `Schedule.md` is a block the dashboard reads:

````
:::{schedule:course code=CS451} Data-Intensive Distributed Computing
```{schedule:info}
link: Learn | https://learn.uwaterloo.ca/d2l/home/1234
link: Lectures | CS451/Lectures
weight: Assignments | 50%
weight: Final exam | 50%
```

- Office hours: Wed 14:00-15:00

- [ ] A3 Inverted Index {due}`2026-10-26` {weight}`Assignments`
:::
````

The checks on courses need the calls around them:

- A course goes at the top level of the note, and its code, letters,
  digits and `-`, appears once in the note.
- An info block goes in a course, one at most. A link line goes to a web
  address starting `http://` or `https://`, or to a note in the vault. Each
  weight row is named once.
- A task has each of `{due}`, `{start}`, `{time}` and `{done}` at most once,
  on its first line.
- A `{weight}` goes on a deadline's first line in a course, at most one per
  deadline, and names one of its course's weight rows exactly.

## Questions

A session's `Notes.md` holds questions, though any note can. A question
goes at the top level of the note and has a title. Its number is its place
in the note, so it is never written.

```markdown
:::{question} Why does page D drop to zero?
Source: {link}`06 - PageRank, slide 26 <06 - PageRank.pdf#page=26>`

:::{box}
Nobody links to D, so nothing ever arrives.
:::

:::{box}
{math:display}`PR(D) = 0`
:::
:::
```

A `{box}` goes directly inside a question, as many as the answer needs.
Clicking a title or a box selects it, and Claude can see which one is. A
question's title works like a heading: it is in the outline, and
`` {link}`Notes#Why does page D drop to zero?` `` goes to it.

## Diagrams

A ` ```{diagram} ` block holds one `<svg>`, in a small part of SVG. The text
after the braces is its label, which a screen reader says, and is needed.
The colours, font and dark mode are the app's.

````markdown
```{diagram} A page passes its rank to another
<svg viewBox="0 0 300 80">
  <circle cx="40" cy="40" r="30"/>
  <line class="arrow" x1="74" y1="40" x2="226" y2="40"/>
  <circle class="teal" cx="260" cy="40" r="30"/>
</svg>
```
````

- **Elements**: `g`, `path`, `circle`, `ellipse`, `rect`, `line`,
  `polyline`, `polygon`, `text` and `tspan`, with their own shape and
  position attributes. Any of them takes `class`, `transform` and
  `opacity`. `text`, and a `g` around it, take `text-anchor` and
  `dominant-baseline`. There are no styles, links, images, scripts or
  comments, and anything else is a problem that names what is allowed.
- **Classes**: `blue`, `teal`, `amber`, `red` and `purple` colour a shape or
  its text, and without one it is grey. `arrow` puts a head at a line's end
  and `both` at both ends. `dashed` and `area` (a fill with no outline) are
  for shapes, and `small`, `bold`, `mono` and `faint` for text.
- `viewBox` is needed. The diagram is drawn at that size, shrinks to two
  thirds of it on a narrow page, and scrolls sideways past that.
- A diagram takes at most 65,536 characters.

## Steps

A `:::{steps}` block holds one diagram and 1 to 12 steps. The picture stays
while the reader goes through the steps with the buttons under it or the
arrow keys. Printed, every step is drawn.

````markdown
:::{steps}
```{diagram} A circle that grows as rank arrives
<svg viewBox="0 0 300 120">
  <circle class="teal" cx="150" cy="60" r="20|45"/>
  <text x="150" y="60" text-anchor="middle" data-step="2">0.625</text>
</svg>
```
:::{step} Start small
The page holds 0.25.
:::
:::{step} Add up arrivals
Now it holds 0.625.
:::
:::
````

Inside steps a diagram's parts can change:

- A number, such as `r` or `x1`, takes a value for each step, split by `|`,
  and moves from one to the next. One value holds for them all.
- `data-step` shows a part only at some steps: `2`, `2-3`, or `2-` from step
  2 on.
- `data-hot` picks a part out in blue at some steps.

## Demos

`` {demo}`damping.html` `` runs an HTML file from the vault, such as a slider
that moves a curve, and `` {demo}`Drag the damping <damping.html>` `` names
it. `{embed}` of the same file shows it with its scripts off.

A demo is sealed off. It has no cookies or storage, cannot reach the app,
your notes or the network, and cannot open windows, send forms or move the
page around it. Everything it needs is in its one file, up to 1 MiB. It
starts with the app's font, form controls and colours, such as `var(--ink)`,
`var(--line)` and `var(--teal)`, light and dark, and is as tall as its
content, up to 1,200 pixels.

One gap is the browser's: Firefox lets a page's script open a WebRTC or an
early connection whatever its headers say. A hostile demo could use that to
tell a server your network address and what you did in the demo. A current
Chrome blocks both, and Safari was not tested. Demos come from your vault,
so only you and Claude write them.

## Limits

A note draws its first 20 note embeds and 20 schedule lists. Past those,
an embed is a link. A note embedded in another draws its own embeds as
links. It runs its first 8 demos, and none from a note embedded in it.
This keeps a page quick whatever a note holds.

## Problems

A call that breaks a rule, such as an unknown plugin, a date that does not
exist or a container that is never closed, is a problem. So is Obsidian
syntax: `[[links]]`, `![[embeds]]`, `$math$` and `$$math$$`,
`> [!note]` callouts, emoji task dates such as `📅 2026-10-26`, and
` ```tasks ` queries. Each problem says what to write instead.

- The app shows problems in place, and lists them above the note and the
  editor with their lines.
- A note written with a key, over MCP or the HTTP API, is refused when it
  has problems it did not have before, and nothing is written. Problems a
  note already had do not block an edit, so an old note can be fixed bit
  by bit. A `move` that makes a file a note checks it as a new note. A note
  written with a key is at most 1 MiB.
- Saving in the web editor is never refused, and neither is restoring a
  version from history.
- A session's title heads its recap note, so it must be plain text.

The Go parser (`internal/syntax`) and the web parser
(`web/src/markdown/syntax.ts`) are tested against the same cases in
`internal/syntax/testdata/cases.json`.

## Obsidian syntax

Nothing rewrites a note for you. Obsidian syntax stays as written and shows
as a problem until it is changed by hand or by Claude:

| Obsidian | Write instead |
|---|---|
| `[[Note#Heading\|shown]]` | `` {link}`shown <Note#Heading>` `` |
| `![[diagram.png\|400]]` | `` {embed width=400}`diagram.png` `` |
| `$x$`, `$$x$$` in a line | `` {math}`x` ``, `` {math:display}`x` `` |
| a `$$` block | a ` ```{math} ` block |
| `> [!tip]- Title` and its lines | `:::{callout:tip fold=closed} Title` … `:::` |
| `📅`, `🛫`, `✅`, `⏰` on a task | `{due}`, `{start}`, `{done}`, `{time}` |
| ` ```tasks ` | ` ```{schedule:list} ` |

Until then a link is not a link, math is not drawn, and the schedule does
not see the dates. Since problems a note already had do not block an edit,
Claude can fix a note bit by bit.

A starter or built-in skill file the user never changed gets its new
default when the server starts.
