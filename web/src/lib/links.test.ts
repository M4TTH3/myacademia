import assert from "node:assert/strict";
import { test } from "node:test";
import { LinkIndex, nameKey, parseLinkInner, resolve } from "./links.ts";

// The same cases as TestResolve in internal/index/index_test.go: the browser
// and the server must resolve links alike.
test("resolve matches the server", () => {
  const files = ["a/Note.md", "b/Note.md", "Note.md", "b/c/Deep.md", "x/img.png"];
  const cases: [string, string, string][] = [
    ["Note", "z/q.md", "Note.md"], // exact vault path wins
    ["Note", "b/q.md", "Note.md"], // still exact over same folder
    ["b/Note", "z/q.md", "b/Note.md"], // path suffix
    ["note.md", "z/q.md", "Note.md"], // case and .md
    ["Deep", "z/q.md", "b/c/Deep.md"], // by name anywhere
    ["img.png", "z/q.md", "x/img.png"], // attachments
    ["../b/Note", "a/q.md", "b/Note.md"], // relative
    ["Missing", "z/q.md", ""],
    ["img", "z/q.md", ""], // non-markdown needs its extension
  ];
  for (const [target, src, want] of cases) {
    const cands = files.filter((f) => nameKey(f) === nameKey(target));
    assert.equal(resolve(target, src, cands), want, `${target} from ${src}`);
  }
  // Same folder beats a deeper match when nothing is exact.
  assert.equal(resolve("Note", "b/q.md", ["a/Note.md", "b/Note.md"]), "b/Note.md");
});

test("the sample vault's links", () => {
  const idx = new LinkIndex([
    "Fall 2026/Schedule.md", "Fall 2026/CS451/Q&A.md", "Fall 2026/CS451/Lectures.md", "Fall 2026/CS451/Cheat sheet.html",
    "Fall 2026/CS451/Slides/05 - Graphs.pdf", "Fall 2026/CS451/Attachments/frontier.png",
    "Fall 2026/CS451/Rewritten notes/05 - Graphs.md",
  ]);
  const note = "Fall 2026/CS451/Rewritten notes/05 - Graphs.md";
  assert.equal(idx.resolve("05 - Graphs.pdf", note), "Fall 2026/CS451/Slides/05 - Graphs.pdf");
  assert.equal(idx.resolve("05 - Graphs", note), note);
  assert.equal(idx.resolve("Q&A", note), "Fall 2026/CS451/Q&A.md");
  assert.equal(idx.resolve("CS451/Lectures", "Fall 2026/Schedule.md"), "Fall 2026/CS451/Lectures.md");
  assert.equal(idx.resolve("frontier.png", "Fall 2026/CS451/Q&A.md"), "Fall 2026/CS451/Attachments/frontier.png");
  assert.equal(idx.resolve("Nowhere", note), "");
  assert.equal(idx.resolve("./../Q&A", note), "Fall 2026/CS451/Q&A.md");
  assert.equal(idx.resolve("../../../../x", note), "");
});

test("parseLinkInner", () => {
  assert.deepEqual(parseLinkInner("05 - Graphs#PageRank|rank"), { target: "05 - Graphs", fragment: "PageRank", alias: "rank" });
  assert.deepEqual(parseLinkInner("deck.pdf#page=7"), { target: "deck.pdf", fragment: "page=7", alias: "" });
  assert.deepEqual(parseLinkInner("Cheat sheet.html\\|cheat"), { target: "Cheat sheet.html", fragment: "", alias: "cheat" });
});

test("ties break on byte length, as in Go", () => {
  // Same depth and folder rank: "aé" is shorter in UTF-16 but as long in bytes, so the path order decides.
  assert.equal(resolve("Note", "z/q.md", ["aé/Note.md", "abc/Note.md"]), "abc/Note.md");
  assert.equal(resolve("/Note", "z/q.md", ["Note.md"]), "Note.md");
});
