import assert from "node:assert/strict";
import { test } from "node:test";
import { lineNow, linesAt } from "./view.ts";

const note = ["# N", "", ":::{box}", "One.", ":::", ":::{box}", "Two.", ":::", "Same.", "Same.", "End."];

test("a place in a note is found again after lines were added above it", () => {
  const after = ["# N", "", ":::{box}", "New.", ":::", ...note.slice(2)];
  assert.equal(lineNow(after, 6, linesAt(note, 6)), 9, "the box that reads the same, not the nearest box");
  assert.equal(lineNow(after, 9, linesAt(note, 9)), 12);
  assert.equal(lineNow(after, 11, linesAt(note, 11)), 14, "at the end of the note");
  assert.equal(lineNow(note, 9, linesAt(note, 9)), 9);
});

test("when what follows it changed too, its own line is enough", () => {
  assert.equal(lineNow(["", "", "", "One.", "More.", ":::"], 2, ["One.", ":::", ":::{box}"]), 4);
  assert.equal(lineNow(["", "Else."], 2, ["Gone.", "", ""]), 2, "or the same line, when it is gone");
});
