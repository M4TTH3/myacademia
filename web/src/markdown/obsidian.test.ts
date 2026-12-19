import assert from "node:assert/strict";
import { test } from "node:test";
import type { Token } from "markdown-it";
import { meta, type CalloutInfo, type TaskInfo, type WikiLink } from "./obsidian.ts";
import { parse, section } from "./parse.ts";

/** Every token, children included, in order. */
function flat(tokens: Token[]): Token[] {
  return tokens.flatMap((t) => [t, ...(t.children ? flat(t.children) : [])]);
}
const of = (src: string, type: string) => flat(parse(src).tokens).filter((t) => t.type === type);
const links = (src: string) => of(src, "wikilink").map((t) => meta<WikiLink>(t));

test("wikilinks: target, heading, alias", () => {
  assert.deepEqual(links("See [[Q&A]] and [[05 - Graphs#PageRank|rank]]."), [
    { target: "Q&A", fragment: "", alias: "", embed: false },
    { target: "05 - Graphs", fragment: "PageRank", alias: "rank", embed: false },
  ]);
  assert.deepEqual(links("[[#Breadth-first search]]"), [{ target: "", fragment: "Breadth-first search", alias: "", embed: false }]);
});

test("embeds: pages, widths, notes", () => {
  assert.deepEqual(links("![[05 - Graphs.pdf#page=3]]\n\n![[frontier.png|400]]"), [
    { target: "05 - Graphs.pdf", fragment: "page=3", alias: "", embed: true },
    { target: "frontier.png", fragment: "", alias: "400", embed: true },
  ]);
  // In a table the alias pipe is escaped.
  const t = links("| a | b |\n|---|---|\n| [[Cheat sheet.html\\|cheat]] | x |");
  assert.deepEqual(t, [{ target: "Cheat sheet.html", fragment: "", alias: "cheat", embed: false }]);
});

test("not wikilinks", () => {
  assert.deepEqual(links("`[[code]]` and [[]] and [[a\nb]] and [[|x]]"), []);
  assert.deepEqual(links("```\n[[fenced]]\n```"), []);
});

test("inline and display math", () => {
  assert.deepEqual(of("A graph $G = (V, E)$ with $|V| = n$.", "math_inline").map((t) => t.content), ["G = (V, E)", "|V| = n"]);
  assert.deepEqual(of("It costs $5 and $10 to enter.", "math_inline"), []);
  assert.deepEqual(of("Escaped \\$x$ is text.", "math_inline"), []);
  assert.deepEqual(of("$$\nPR(v) = \\frac{1-d}{N}\n$$", "math_display").map((t) => t.content), ["PR(v) = \\frac{1-d}{N}"]);
  assert.deepEqual(of("$$x^2$$", "math_display").map((t) => t.content), ["x^2"]);
  assert.deepEqual(of("Inline display $$x^2$$ here.", "math_inline_display").map((t) => t.content), ["x^2"]);
  // Math is not parsed as markdown.
  assert.deepEqual(of("$a_1 * b_2 * c$", "em_open"), []);
});

test("display math inside a callout interrupts a paragraph", () => {
  const src = "> [!note] Distance update\n> A node's distance is\n> $$\n> d_k(v) = \\min(a, b)\n> $$";
  const math = of(src, "math_display");
  assert.equal(math.length, 1);
  assert.equal(math[0].content, "d_k(v) = \\min(a, b)");
});

test("callouts: kind, title, fold", () => {
  const open = of("> [!warning] One job per hop\n> Each iteration is a full job.", "callout_open");
  assert.deepEqual(open.map((t) => meta<CalloutInfo>(t)), [{ kind: "warning", fold: "", title: "One job per hop" }]);
  assert.equal(of("> [!warning] One job per hop\n> Body.", "callout_close").length, 1);
  assert.equal(of("> [!warning] One job per hop\n> Body.", "blockquote_open").length, 0);
  const folded = meta<CalloutInfo>(of("> [!note]- Why not just count in-links?\n> Easy to game.", "callout_open")[0]);
  assert.equal(folded.fold, "-");
  // No title: the kind, capitalised.
  assert.equal(meta<CalloutInfo>(of("> [!tip]\n> Body.", "callout_open")[0]).title, "Tip");
  // The body keeps its markdown, and the title is parsed as markdown too.
  const toks = flat(parse("> [!note] About $x$\n> Body with **bold**.").tokens);
  assert.ok(toks.some((t) => t.type === "math_inline" && t.content === "x"));
  assert.ok(toks.some((t) => t.type === "strong_open"));
  assert.ok(!toks.some((t) => t.type === "text" && t.content.includes("[!note]")));
  // A plain blockquote stays a blockquote (the lecturer's notes).
  assert.equal(of("> At web scale the matrix is hopeless.", "blockquote_open").length, 1);
});

test("tasks: state, line and dates", () => {
  const src = "# Schedule\n\n- [x] A1 MapReduce 📅 2026-10-05 ✅ 2026-10-05\n- [ ] A4 Graph Algorithms 📅 2026-11-04\n- not a task";
  const items = of(src, "list_item_open");
  assert.deepEqual(items.map((t) => (t.meta?.task as TaskInfo | undefined) ?? null), [
    { char: "x", checked: true, line: 2 },
    { char: " ", checked: false, line: 3 },
    null,
  ]);
  const dates = of(src, "task_date").map((t) => t.meta);
  assert.deepEqual(dates, [
    { kind: "due", date: "2026-10-05" },
    { kind: "done", date: "2026-10-05" },
    { kind: "due", date: "2026-11-04" },
  ]);
  const text = of(src, "text").map((t) => t.content);
  assert.ok(text.includes("A4 Graph Algorithms"));
  assert.ok(!text.some((s) => s.includes("[ ]") || s.includes("📅")));
});

test("front matter is kept out of the page", () => {
  const { tokens, env } = parse("---\ncourse: CS451\nlecture: 5\n---\n\n# 05 - Graphs\n");
  assert.equal(env.frontMatter, "course: CS451\nlecture: 5\n");
  assert.ok(!flat(tokens).some((t) => t.type === "hr" || (t.type === "text" && t.content.includes("course"))));
  // A rule later in the note is still a rule.
  assert.equal(of("Text\n\n---\n\nMore", "hr").length, 1);
});

test("headings get unique ids for the outline", () => {
  const { env } = parse("# Graphs\n## PageRank\n## PageRank\n### Why $d$?");
  assert.deepEqual(env.headings, [
    { level: 1, text: "Graphs", id: "graphs" },
    { level: 2, text: "PageRank", id: "pagerank" },
    { level: 2, text: "PageRank", id: "pagerank-1" },
    { level: 3, text: "Why d?", id: "why-d" },
  ]);
});

test("raw HTML is text, except <br>", () => {
  const toks = flat(parse('<script>alert(1)</script> a<br>b <img src=x onerror=alert(1)>').tokens);
  assert.ok(!toks.some((t) => t.type === "html_inline" || t.type === "html_block"));
  assert.equal(toks.filter((t) => t.type === "hardbreak").length, 1);
  assert.ok(toks.some((t) => t.type === "text" && t.content.includes("<script>")));
});

test("unsafe link schemes are not links", () => {
  const toks = flat(parse("[x](javascript:alert(1)) [y](data:text/html,hi) [ok](https://example.com)").tokens);
  assert.deepEqual(toks.filter((t) => t.type === "link_open").map((t) => t.attrGet("href")), ["https://example.com"]);
});

test("an embed's section is the first heading with that text", () => {
  const { tokens } = parse("# Note\n## Step 2\nTwo.\n## Step\nOne.\n## Step 2\nAgain.\n### Detail\nMore.\n## End\n");
  const texts = (frag: string) => section(tokens, frag).filter((t) => t.type === "inline").map((t) => t.content);
  assert.deepEqual(texts("Step 2"), ["Step 2", "Two."]);
  assert.deepEqual(texts("step"), ["Step", "One."]);
  assert.equal(texts("Missing").length, 10);
  assert.equal(texts("^block").length, 10);
});
