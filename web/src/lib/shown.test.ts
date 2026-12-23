import assert from "node:assert/strict";
import { test } from "node:test";
import { backAt, claimDelay, current, followMove, leftAt, nameOf, pickPane, type Notice, type Stop } from "./shown.ts";
import { moved, type Pane } from "./workspace.ts";

test("the focused window claims first, then the one used last", () => {
  const hour = 3600_000;
  const order = [claimDelay(true, hour), claimDelay(false, 0), claimDelay(false, 5_000), claimDelay(false, 60_000), claimDelay(false, hour)];
  assert.deepEqual(order, [...order].sort((a, b) => a - b));
  assert.equal(new Set(order).size, 5);
  assert.ok(order[4] < 1500, "well inside the 2 seconds the tool waits");
});

test("Claude opens things in the second pane, and never in place of the page being read", () => {
  const at = (over: object) => ({ main: "deck.pdf", side: null, split: false, room: true, editing: new Set<Pane>(), ...over });
  assert.equal(pickPane("Notes.md", at({})), "side");
  assert.equal(pickPane("deck.pdf", at({})), "side", "the same file still gets a pane of its own");
  assert.equal(pickPane("Notes.md", at({ split: true, side: "x.md" })), "side");
  assert.equal(pickPane("Notes.md", at({ split: true, side: "x.md", main: "Notes.md" })), "main", "already open beside something else");
  assert.equal(pickPane("Notes.md", at({ split: true, side: "Notes.md", main: "Notes.md" })), "side");
  assert.equal(pickPane("Notes.md", at({ split: true, side: "x.md", main: "Notes.md", editing: new Set(["main"]) })), "side");
  assert.equal(pickPane("Notes.md", at({ room: false })), "main", "no room for two");
  assert.equal(pickPane("Notes.md", at({ split: true, side: "x.md", room: false })), "side", "split already, though narrow");
});

test("places are called what a reader calls them", () => {
  assert.equal(nameOf({ path: "Fall 2026/CS451/Slides/05 - Graphs.pdf", page: 25 }), "slide 25");
  assert.equal(nameOf({ path: "Books/Algorithms.pdf" }), "page 1");
  assert.equal(nameOf({ path: "Fall 2026/CS451/Lectures.md" }), "Lectures");
  assert.equal(nameOf({ path: "Sessions/x/Notes.md", label: "question 2" }), "question 2");
  assert.equal(nameOf({ path: null, url: "/" }), "the dashboard");
  assert.equal(nameOf({ path: null, url: "/sessions/PageRank" }), "the session");
  assert.equal(nameOf({ path: null, url: "/history/a.md" }), "the history");
});

const stop = (over: Partial<Stop>): Stop => ({ pane: "main", path: null, url: "/", spot: {}, panel: null, name: "", ...over });

test("the way back reads as a sentence", () => {
  assert.equal(backAt(stop({ path: "Slides/a.pdf", name: "slide 25" })), "on slide 25");
  assert.equal(backAt(stop({ path: "Lectures.md", name: "Lectures" })), "in Lectures");
  assert.equal(backAt(stop({ name: "the dashboard" })), "on the dashboard");
  assert.equal(backAt(stop({ name: "the session" })), "in the session");
  assert.equal(backAt(stop({ name: "your files" })), "in your files");
  assert.equal(backAt(stop({ pane: "side", name: "Longer note" })), "in Longer note", "beside a second pane that was closed");
});

test("closing the second pane leads to where the first one is by now", () => {
  const n: Notice = { kind: "shown", pane: "side", here: "Notes.md", target: { path: "Notes.md" }, from: stop({ pane: "side", name: "slide 5" }) };
  const first = { path: "Slides/a.pdf", page: 16, url: "/files/Slides/a.pdf" };
  assert.equal(current(n, first).from?.name, "slide 16");
  assert.equal(current({ ...n, kind: "back" }, first).from?.name, "slide 5", "it says where the reader came back to");
  const beside = { ...n, from: stop({ pane: "side", path: "b.md", name: "b" }) };
  assert.equal(current(beside, first), beside);
  const panel = { ...n, from: stop({ pane: "side", name: "slide 5", panel: { path: "Slides/a.pdf", page: 5 } }) };
  assert.equal(current(panel, first), panel, "the slide panel opens again as it was");
});

test("the way back follows a rename", () => {
  const n: Notice = {
    kind: "shown", pane: "side", here: "a/Notes.md", target: { path: "a/Notes.md", line: 4 },
    from: stop({ pane: "side", path: "a/deck.pdf", panel: { path: "a/deck.pdf", page: 2 } }),
  };
  const after = followMove(n, (p) => moved(p, "a", "b"));
  assert.equal(after.here, "b/Notes.md");
  assert.deepEqual(after.target, { path: "b/Notes.md", line: 4 });
  assert.equal(after.from?.path, "b/deck.pdf");
  assert.equal(after.from?.panel?.path, "b/deck.pdf");
  // Its name goes with it, and so do the addresses that hold a path.
  const renamed = (from: Partial<Stop>, a: string, b: string) => followMove({ ...n, from: stop(from) }, (p) => moved(p, a, b)).from;
  assert.equal(renamed({ path: "a/A.md", name: "A" }, "a/A.md", "a/A2.md")?.name, "A2");
  assert.equal(renamed({ path: "a/x.pdf", name: "slide 2" }, "a", "b")?.name, "slide 2");
  assert.equal(renamed({ url: "/sessions/Page%20Rank" }, "Sessions/Page Rank", "Sessions/Ranks & more")?.url, "/sessions/Ranks%20%26%20more");
  assert.equal(renamed({ url: "/history/a/A.md" }, "a", "b")?.url, "/history/b/A.md");
  assert.equal(renamed({ url: "/sessions" }, "Sessions/x", "Sessions/y")?.url, "/sessions");
  assert.equal(followMove({ ...n, here: "/sessions/x" }, (p) => moved(p, "Sessions/x", "Sessions/y")).here, "/sessions/y");
});

test("where a session was left, in words", () => {
  const deck = { path: "Fall 2026/CS451/Slides/05 - Graphs.pdf", page: 12 };
  const notes = { path: "Sessions/Graphs/Notes.md", line: 40 };
  assert.equal(leftAt(deck, notes), "05 - Graphs, slide 12, beside Notes");
  assert.equal(leftAt(notes, deck), "Notes, beside 05 - Graphs");
  assert.equal(leftAt({ path: "Papers/PageRank.pdf" }, null), "PageRank, page 1");
});
