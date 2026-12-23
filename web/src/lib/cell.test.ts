import assert from "node:assert/strict";
import { test } from "node:test";
import { same } from "./cell.ts";

test("a part is one box of one question of one note", () => {
  const c = { path: "a.md", question: 1, box: 2 };
  assert.ok(same(c, { ...c }));
  for (const other of [{ path: "b.md" }, { question: 2 }, { box: 0 }]) assert.ok(!same(c, { ...c, ...other }));
  assert.ok(!same(c, null));
});
