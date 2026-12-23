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
const links = new LinkIndex([notePath, "Fall 2026/CS451/Other.md", "Fall 2026/CS451/Graphs.pdf", "Fall 2026/CS451/pic.png", "Fall 2026/CS451/page.html"]);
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
  assert.match(html, /<div class="cell box" data-line="4" role="group" tabindex="0" aria-label="Question 1, box 1"><div class="box-in"><p data-line="5">One\.<\/p>/);
  assert.match(html, /<h2 id="then">Then\?<\/h2><\/div><p data-line="10">Source code is not a source\.<\/p>/);
  // Only a note's own view has parts to pick.
  assert.doesNotMatch(draw(src), /tabindex|aria-label="Question/);
});

test("HTML in a note is text", () => {
  assert.doesNotMatch(draw("<script>x</script> <img src=x onerror=y>\n\n<div onclick=z>\n"), /<(script|img|div onclick)/);
});
