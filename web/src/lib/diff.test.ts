import assert from "node:assert/strict";
import { test } from "node:test";
import { lineDiff } from "./diff.ts";

test("lineDiff", () => {
  assert.deepEqual(lineDiff("a\nb\n", "a\nb\n"), []);
  const src = Array.from({ length: 20 }, (_, i) => `line ${i + 1}\n`).join("");
  assert.deepEqual(lineDiff(src, src.replace("line 10\n", "ten\n")), [
    { kind: "hunk", text: "Line 7" },
    { kind: "same", text: " line 7" }, { kind: "same", text: " line 8" }, { kind: "same", text: " line 9" },
    { kind: "del", text: "-line 10" }, { kind: "add", text: "+ten" },
    { kind: "same", text: " line 11" }, { kind: "same", text: " line 12" }, { kind: "same", text: " line 13" },
  ]);
  // Only the last line break differs.
  assert.deepEqual(lineDiff("a\n", "a")?.map((l) => l.text), ["Line 1", "-a", "+a", "No line break at the end"]);
});
