import assert from "node:assert/strict";
import { test } from "node:test";
import { followPick, movePick, pick, pickedCell, same } from "./cell.ts";

const c = { path: "a.md", question: 1, box: 2, id: "why" };

test("a part is one box of one question of one note", () => {
  assert.ok(same(c, { ...c }));
  for (const other of [{ path: "b.md" }, { id: "how" }, { box: 0 }]) assert.ok(!same(c, { ...c, ...other }));
  assert.ok(!same(c, null));
});

test("the picked part stays with its question", () => {
  pick(c);
  const after = [{ id: "notes" }, { id: "new", question: 1 }, { id: "why", question: 2 }];
  followPick("b.md", []);
  assert.equal(pickedCell(), c, "another note's change is not its own");
  followPick("a.md", after);
  followPick("a.md", after); // open in both panes
  assert.deepEqual(pickedCell(), { ...c, question: 2 });
  movePick((p) => (p === "a.md" ? "b.md" : p));
  assert.deepEqual(pickedCell(), { ...c, question: 2, path: "b.md" });
  followPick("b.md", [{ id: "new", question: 1 }, { id: "why" }]);
  assert.equal(pickedCell(), null, "a heading is no question");
});
