import assert from "node:assert/strict";
import { test } from "node:test";
import { slugify } from "../lib/paths.ts";
import { parse } from "./parse.ts";
import { recapParts } from "./recap.ts";
import type { Heading } from "./syntax.ts";

const questions: Heading[] = ["Why?", "How {math}`d`?"].map((text, i) => ({ level: 2, text, id: slugify(text), question: i + 1 }));
const find = (path: string, fragment: string) => (path === "Notes" ? questions.find((q) => q.id === slugify(fragment)) : undefined);
const cut = (src: string) => recapParts(parse(src).tokens, find).map((p) => ({
  to: p.question?.question ?? 0,
  text: p.tokens.filter((t) => t.type === "inline").map((t) => (t.children ?? []).map((c) => c.content).join("")).join("|"),
}));
const why = "{link}`Question 1 <Notes#Why?>`";

test("a point that links to a question leads there, and the link that ends it goes", () => {
  assert.deepEqual(cut(`Before.\n\n## Topic\n\n### A\nIt moves. ${why}\n\n### B\nNo link.\n\n### C\nOne.\n\n${why}\n\n## Next\nEnd.`), [
    { to: 0, text: "Before.|Topic" }, { to: 1, text: "A|It moves. " }, { to: 0, text: "B|No link." }, { to: 1, text: "C|One." }, { to: 0, text: "Next|End." },
  ]);
});

test("a link in the middle stays, and the first question wins", () => {
  assert.deepEqual(cut(`### A\nSee ${why} for more.`), [{ to: 1, text: `A|See ${why} for more.` }]);
  assert.equal(cut(`### A\n${why} and {link}\`Q2 <Notes#How {math}\`d\`?>\``)[0].to, 1);
});

test("links elsewhere, other headings and an older recap stay as they are", () => {
  assert.deepEqual(cut("### A\nX. {link}`Other`"), [{ to: 0, text: "A|X. {link}`Other`" }]);
  assert.deepEqual(cut(`## A\nX. ${why}`).map((p) => p.to), [0]);
  assert.deepEqual(cut("### A\nX. {link}`Gone <Notes#Not there>`").map((p) => p.to), [0]);
  assert.deepEqual(recapParts(parse("").tokens, find), []);
});
