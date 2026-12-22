import assert from "node:assert/strict";
import { test } from "node:test";
import { decode, decodePath, encodePath, fileUrl, pageOf, trashHome } from "./paths.ts";

test("paths survive the URL", () => {
  for (const p of ["Fall 2026/CS451/Q&A.md", "a#b/c?d.md", "100% sure.md", "Café/ノート.md", "a+b=c;d,e@f.md"]) {
    const enc = encodePath(p);
    assert.doesNotMatch(enc, /[ #?]/, p);
    assert.equal(decodePath(enc), p);
    assert.equal(new URL(fileUrl(p), "http://x").pathname, "/files/" + enc);
  }
});

test("a malformed escape is left as it is", () => {
  assert.equal(decode("%C3"), "%C3");
  assert.equal(decode("100%"), "100%");
  assert.equal(decodePath("a%20b/%E0%A4%A"), "a b/%E0%A4%A");
});

test("the trash gives back the path an item had", () => {
  for (const [p, want] of [
    [".trash/a/b.md", "a/b.md"],
    [".trash/Reading (2025).md", "Reading (2025).md"],
    [".trash/a/b (trash 2).md", "a/b.md"],
    [".trash/a/b (2) (trash 13).md", "a/b (2).md"],
    [".trash/Sessions/Graphs (2)", "Sessions/Graphs (2)"],
    [".trash/Sessions/Graphs (2) (trash 2)", "Sessions/Graphs (2)"],
    [".trash/Notes (trash 2)/a.md", "Notes/a.md"],
    [".trash/v1.2 (trash 2)", "v1.2"],
    [".trash/Makefile (trash 3)", "Makefile"],
    [".trash/on (trash 2) day.md", "on (trash 2) day.md"],
  ]) assert.equal(trashHome(p), want);
});

test("pageOf", () => {
  assert.equal(pageOf("page=7"), 7);
  assert.equal(pageOf("page=0"), 1);
  assert.equal(pageOf("Heading"), 1);
  assert.equal(pageOf(""), 1);
});
