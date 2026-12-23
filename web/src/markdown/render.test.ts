import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import type { AppState } from "../app/context.tsx";
import type { RenderOptions } from "./render.tsx";

// Node cannot run JSX, so Vite compiles the renderer.
const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)), configFile: false, logLevel: "error", appType: "custom",
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true },
});
after(() => vite.close());
const { Markdown } = await vite.ssrLoadModule("/src/markdown/render.tsx") as typeof import("./render.tsx");
const { AppContext } = await vite.ssrLoadModule("/src/app/context.tsx") as typeof import("../app/context.tsx");
const { LinkIndex } = await vite.ssrLoadModule("/src/lib/links.ts") as typeof import("../lib/links.ts");
const { parse } = await vite.ssrLoadModule("/src/markdown/parse.ts") as typeof import("./parse.ts");

const notePath = "Fall 2026/CS451/Note.md";
const links = new LinkIndex([notePath, "Fall 2026/CS451/Other.md", "Fall 2026/CS451/Graphs.pdf", "Fall 2026/CS451/pic.png", "Fall 2026/CS451/page.html", "Fall 2026/CS451/artifacts/page.html"]);
const app = { links, tree: [], folders: new Set(), courseClass: () => "", codeClass: () => "" } as unknown as AppState;
const opts: RenderOptions = { notePath, links, openSource: () => {}, ancestors: [notePath] };

/** The HTML a note is drawn as. */
function draw(src: string, more: Partial<RenderOptions> = {}): string {
  const { tokens } = parse(src);
  return renderToStaticMarkup(createElement(AppContext.Provider, { value: app }, createElement(Markdown, { tokens, opts: { ...opts, ...more } })));
}

interface Case { name: string; src: string; problems: { line: number; message: string }[] }
const testdata = (name: string): Case[] => JSON.parse(readFileSync(new URL("../../../internal/syntax/testdata/" + name, import.meta.url), "utf8"));

const text = (s: string) => renderToStaticMarkup(createElement("i", null, s)).slice(3, -4);

test("every shared case draws, and says what the check found wrong", () => {
  for (const c of [...testdata("cases.json"), ...testdata("fuzz.json")]) {
    let html = "";
    try {
      html = draw(c.src);
    } catch (e) {
      assert.fail(`${c.name}: ${e}\n${c.src}`);
    }
    if (html.includes("<img") || c.src.includes("![")) continue; // alt text cannot show a problem
    // Of two on one line, the page may show only the first.
    for (const p of c.problems) {
      assert.ok(c.problems.some((o) => o.line === p.line && html.includes(text(o.message))), `${c.name}: line ${p.line} does not show "${p.message}"`);
    }
  }
});

test("embeds draw by kind, and a missing file says so", () => {
  assert.match(draw("{embed}`pic.png`"), /<img src="[^"]*pic\.png"/);
  assert.match(draw("{embed}`page.html`"), /<iframe[^>]* sandbox=""/);
  assert.match(draw("{embed}`Graphs.pdf#page=2`"), /Graphs/);
  assert.match(draw("{link}`Other#A part`"), /href="[^"]*Other[^"]*#a-part"/);
  assert.match(draw("{link}`Nope`"), /is-unresolved/);
});

test("a question shows its number, title and source, with its boxes under it", () => {
  const src = ":::{question} Why {math}`d`?\nSource: {link}`slide 2 <Graphs.pdf#page=2>`\n\n:::{box}\nOne.\n:::\n:::\n\n:::{question} Then?\nSource code is not a source.\n:::\n";
  const html = draw(src, { cells: true });
  assert.match(html, /<div class="cell question-head" data-line="1" role="group" tabindex="0" aria-label="Question 1"><span class="question-n num">1<\/span><h2 id="why-d">/);
  assert.match(html, /<p class="question-src">.*?<span><a href="[^"]*Graphs\.pdf#page=2">slide 2<\/a><\/span><\/p>/);
  assert.equal(html.match(/slide 2/g)?.length, 1);
  assert.match(html, /<div class="cell box" data-line="4" role="group" tabindex="0" aria-label="Question 1, box 1"><div class="box-in"><p data-line="5">One\.<\/p>/);
  assert.match(html, /<h2 id="then">Then\?<\/h2><\/div><p data-line="10">Source code is not a source\.<\/p>/);
  // Only a note's own view has parts to pick.
  assert.doesNotMatch(draw(src), /tabindex|aria-label="Question/);
});

const stepped = `:::{steps}
\`\`\`{diagram} Rank & links
<svg viewBox="0 0 450 220">
  <line class="arrow" x1="1" y1="2" x2="30|40" y2="4" data-hot="2"/>
  <g class="teal"><path class="both dashed" d="M0 0L1 1"/></g>
  <circle r="31|47" cx="5" cy="5" data-hot="1-"/>
  <text x="1" y="2" data-step="2" text-anchor="middle">A &amp; B &lt;c></text>
</svg>
\`\`\`
:::{step} Start {math}\`x\`
One.
:::
:::{step} Then
Two.
:::
:::
`;

test("steps share a picture, drawn at the first one", () => {
  const html = draw(stepped);
  assert.match(html, /<div class="steps" data-line="1"><div class="diagram" data-line="2"><svg viewBox="0 0 450 220" role="img" aria-label="Rank &amp; links"/);
  assert.match(html, /<line x1="1" y1="2" y2="4" x2="30" class="arrow" marker-end="url\(#(arrow\w+)-plain\)"><\/line>/);
  assert.match(html, /<g class="teal"><path d="M0 0L1 1" class="both dashed" marker-end="url\(#(arrow\w+)-teal\)" marker-start="url\(#\1-teal\)"><\/path><\/g>/);
  assert.match(html, /<circle cx="5" cy="5" r="31" class="hot"><\/circle>/);
  assert.match(html, /<text x="1" y="2" text-anchor="middle" class="is-off">A &amp; B &lt;c&gt;<\/text>/);
  // A tab for each, the first picked, and its text.
  const tabs = [...html.matchAll(/<button type="button" role="tab" id="([^"]*)" aria-controls="([^"]*)" aria-selected="(\w+)" tabindex="(-?\d)">/g)];
  assert.deepEqual(tabs.map((m) => [m[3], m[4]]), [["true", "0"], ["false", "-1"]]);
  const panels = [...html.matchAll(/<div class="(step[^"]*)" role="tabpanel" id="([^"]*)" aria-labelledby="([^"]*)"><div data-line="(\d+)">/g)];
  assert.deepEqual(panels.map((m) => [m[1], m[2], m[3], m[4]]), [["step", tabs[0][2], tabs[0][1], "10"], ["step is-off", tabs[1][2], tabs[1][1], "13"]]);
});

test("a diagram that is refused is not drawn", () => {
  for (const bad of ['<image href="x"/>', '<rect onclick="x()"/>', '<rect data-step="1"/>', "<script>x</script>"]) {
    const html = draw(`\`\`\`{diagram} D\n<svg viewBox="0 0 9 9">${bad}</svg>\n\`\`\`\n`);
    assert.match(html, /syntax-problem/, bad);
    assert.doesNotMatch(html, /<svg viewBox="0 0 9 9"|<image|<script/, bad);
  }
});

/** draw, with the page's theme there to read. */
function drawThemed(src: string, more: Partial<RenderOptions> = {}): string {
  Object.assign(globalThis, { document: { documentElement: { dataset: { theme: "light" } } } });
  try {
    return draw(src, more);
  } finally {
    Reflect.deleteProperty(globalThis, "document");
  }
}

test("a demo runs in a sealed frame", () => {
  const html = drawThemed("{demo}`Drag it <page.html>`");
  assert.match(html, /<iframe class="demo" src="\/api\/demo\/Fall%202026\/CS451\/page\.html\?theme=light" sandbox="allow-scripts" title="Drag it" loading="lazy"/);
  assert.equal(html.match(/sandbox="[^"]*"/g)?.join(), 'sandbox="allow-scripts"');
  assert.match(drawThemed("{demo}`Drag it <./artifacts/page.html>`"), /src="\/api\/demo\/Fall%202026\/CS451\/artifacts\/page\.html\?/);
  // An embed of the same page still runs nothing.
  assert.match(draw("{embed}`page.html`"), /<iframe[^>]* sandbox=""/);
  assert.match(draw("{demo}`gone.html`"), /is-unresolved[^>]*>gone/);
  assert.match(draw("{demo}`pic.png`"), /class="syntax-bad" title="a demo is an HTML file/);
});

test("a note runs at most eight demos, and an embedded note runs none", () => {
  const html = drawThemed("{demo}`page.html`\n\n".repeat(10));
  assert.equal(html.match(/<iframe/g)?.length, 8);
  assert.equal(html.match(/Only 8 demos run in one note\./g)?.length, 2);
  const inside = draw("{demo}`Drag it <page.html>`", { ancestors: ["Outer.md", notePath] });
  assert.doesNotMatch(inside, /<iframe/);
  assert.match(inside, /<a href="\/files\/[^"]*">Drag it<\/a>/);
});

test("HTML in a note is text", () => {
  assert.doesNotMatch(draw("<script>x</script> <img src=x onerror=y>\n\n<div onclick=z>\n"), /<(script|img|div onclick)/);
});
