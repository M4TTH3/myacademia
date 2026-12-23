---
name: session-notes
description: How to write a learning session's Notes.md, with a question in full, boxes of one idea each, diagrams the reader steps through, and demos they can drag. Load it with session-recap, before the first question of a session goes into its notes, or when the user asks for a diagram, steps or a demo. Built in.
---

# Session notes

`Notes.md` in the session's folder holds every question of the session in full, so the user can read them there instead of scrolling back in the chat. `Recap.md` beside it keeps a line or two on each (the session-recap skill).

- Add a question once its answer has landed, with `edit_file`, at the end of the note. A follow-up on the same thing goes into the question it belongs to, as another box.
- Then `show` it (`path`, and `heading` set to the question's title). It opens beside what the user is reading, with a button that takes them back.
- The app numbers the questions from the top. The user says "add a diagram to question 2", so keep their order and never write a number yourself. `resume_session` lists them with their lines, and `viewing` says which question or box the user has selected.

## A question

A `:::{question}` block at the top level of the note, with the question in the user's words as its title. Under it a `Source:` line with a link to the slide or page. Then boxes.

A `:::{box}` holds one idea, as many boxes as the answer needs, and nothing else goes in a question. The first says the answer in a sentence or two. After it come only what helped, one to a box: a picture, a worked line of maths, a small table, a few lines of code.

`````markdown
# PageRank questions: notes

:::{question} How does rank actually move between pages?
Source: {link}`06 - PageRank, slide 25 <06 - PageRank.pdf#page=25>`

:::{box}
Every page sends its rank out along its links, then adds up what came in.
:::

:::{box}
:::{steps}
```{diagram} Four pages as circles sized by rank, with arrows for the links between them
<svg viewBox="100 24 450 220">
  <line class="arrow" x1="140" y1="96" x2="140" y2="171|171|177|176" data-hot="2-3"/>
  <line class="arrow" x1="174" y1="67" x2="300|300|285|287" y2="115|115|110|110" data-hot="2-3"/>
  <line class="arrow" x1="172|172|166|167" y1="194|194|196|196" x2="297|297|282|284" y2="146|146|152|151" data-hot="3"/>
  <line class="arrow" x1="296|296|281|283" y1="129|129|123|124" x2="170" y2="81"/>
  <line class="arrow" x1="476|476|487|485" y1="134" x2="365|365|381|379" y2="134" data-hot="3"/>
  <circle cx="140" cy="62" r="31"/>
  <circle cx="140" cy="206" r="31|31|25|26"/>
  <circle class="teal" cx="330" cy="134" r="31|31|47|45"/>
  <circle cx="510" cy="134" r="31|31|20|22"/>
  <g text-anchor="middle" dominant-baseline="central">
    <text class="bold" x="140" y="55">A</text>
    <text class="bold" x="140" y="199">B</text>
    <text class="bold" x="330" y="127">C</text>
    <text class="bold" x="510" y="127">D</text>
    <g class="small faint">
      <text x="140" y="71">0.25</text>
      <text x="140" y="215" data-step="1-2">0.25</text>
      <text x="140" y="215" data-step="3">0.125</text>
      <text x="140" y="215" data-step="4">0.14</text>
      <text x="330" y="143" data-step="1-2">0.25</text>
      <text x="330" y="143" data-step="3">0.625</text>
      <text x="330" y="143" data-step="4">0.57</text>
      <text x="510" y="143" data-step="1-2">0.25</text>
      <text x="510" y="143" data-step="3">0</text>
      <text x="510" y="143" data-step="4">0.04</text>
    </g>
  </g>
</svg>
```
:::{step} Start equal
Four pages share a total of 1, so each holds 0.25.
:::
:::{step} Split over links
A has two links, so B and C are each sent half of its 0.25, which is 0.125.
:::
:::{step} Add up arrivals
C gets 0.125 from A, 0.25 from B and 0.25 from D. Nobody links to D, so it is left with 0.
:::
:::{step} Add damping
15% of all rank is shared out evenly, so D now holds 0.04 instead of 0.
:::
:::
:::

:::{box}
**What C receives in one round**

{math:display}`0.125 + 0.25 + 0.25 = 0.625`
:::
:::
`````

## Files

Diagrams and steps are written in the note itself. Everything that is a file of its own, such as a demo or a picture, goes in `artifacts/` in the session's folder, never beside `Notes.md`.

## Which picture

Use the least that makes the point: a sentence, then a table, then one diagram, then steps, then a demo.

- **A diagram** is for how things connect or how big they are next to each other.
- **Steps** are for something that changes in an order: an algorithm's rounds, a proof's moves, data moving through a system.
- **A demo** is for a value the user should change to feel what it does.

A slide that already shows it well is enough: `` {embed}`06 - PageRank.pdf#page=25` ``.

## Diagrams

A ` ```{diagram} ` block holds one `<svg>`. The words after the braces are its label, read aloud to someone who cannot see it: say what the picture shows. The app gives it its own colours, font and dark mode, so there are no styles, colours or font sizes to write.

- Elements: `g`, `path`, `circle`, `ellipse`, `rect`, `line`, `polyline`, `polygon`, `text` and `tspan`. No comments.
- The `viewBox` is the size in pixels. Keep it about 450 wide so it fits a phone, and crop it to the drawing.
- Classes, several at once if needed: a colour (`blue`, `teal`, `amber`, `red`, `purple`, and grey without one), `arrow` (a head at the end), `both` (at both ends), `dashed`, `area` (a fill with no outline), and for text `small`, `bold`, `mono` and `faint`.
- Grey for everything, one colour for the thing the question is about. A second colour only for a second thing.
- Set `text-anchor="middle" dominant-baseline="central"` once, on a `<g>` around the text, and each `x` and `y` is the middle of its words. Text is 15 pixels high, about 8 wide per letter, and `small` is 12.5.
- End an arrow about 4 pixels before the shape it points at. Two arrows between the same shapes run side by side, not on top of each other.

## Steps

A `:::{steps}` block holds one diagram, then a `:::{step} Short title` for each step with a sentence or two. The picture stays, and the user goes through the steps under it.

- One picture, one change at a time. If a step needs another picture, it is another question or box.
- Three to six steps. Titles of two or three words that say what happens: "Split over links".
- A number that differs per step is written with `|`, one value for each step: `r="31|31|47|45"`. It moves smoothly from one to the next. One value holds for all of them.
- `data-step="3"` shows a part only at step 3, `2-3` at both, `2-` from step 2 on. Text that changes is one `<text>` for each wording.
- `data-hot="3"` picks a part out in blue at step 3. Use it for what the step's sentence is about.
- To follow a shape that grows, draw the arrow as a `line` and give its ends a value per step. A `path` cannot move.
- Work the numbers out before you draw, and check that what the picture shows at each step is what its text says.

## Demos

`` {demo}`What damping does <./artifacts/damping.html>` `` runs an HTML file in the note. Write the file with `write_file` to `artifacts/` in the session's folder: only the body, with its `<style>` and `<script>` in it. Start the path in the note with `./`, so it is this session's file even if another has one of the same name.

````html
<label for="d">Damping <output id="v"></output></label>
<input type="range" id="d" min="0" max="1" step="0.05" value="0.85">
<p>Rank shared out evenly, whatever the links:</p>
<svg viewBox="0 0 450 30"><rect id="bar" y="6" height="18" rx="4" fill="var(--teal)"/></svg>
<script>
  const d = document.getElementById("d");
  d.oninput = () => {
    document.getElementById("v").textContent = Number(d.value).toFixed(2);
    document.getElementById("bar").setAttribute("width", 450 * (1 - d.value));
  };
  d.oninput();
</script>
````

- It is sealed off: no network, no libraries, no storage, no other files, no forms. Everything it needs is in the file.
- The page already has the app's font, form controls and colours, light and dark. Colour with `var(--ink)`, `var(--ink-2)`, `var(--line)`, `var(--soft)`, `var(--mark)`, `var(--blue)`, `var(--teal)`, `var(--amber)`, `var(--red)` and `var(--purple)`, never fixed ones.
- One or two controls, a label on each, the value shown, and a line that says what moves. It starts at the value from the slides and draws at once.
- It fits any width, down to 300 pixels, and is as tall as what is in it, so nothing in it has a height in `vh`.
