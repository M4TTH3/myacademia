import assert from "node:assert/strict";
import { test } from "node:test";
import type { Session } from "./api.ts";
import { nest, sessionSummary } from "./sessions.ts";

const s = (id: string, lastActive: string, parent = "", points = 0, fileCount = 0): Session => ({
  id, title: id, course: "", parent, status: "open", started: lastActive, lastActive, points, fileCount,
  folder: "Sessions/" + id, recap: `Sessions/${id}/Recap.md`, notes: "",
});

test("sessions nest under their parents, most recent first at each level", () => {
  const roots = nest([
    s("A", "2026-10-01T10:00:00Z"),
    s("B", "2026-10-03T10:00:00Z"),
    s("A child", "2026-10-05T10:00:00Z", "A"),
    s("A older child", "2026-10-02T10:00:00Z", "A"),
    s("Orphan", "2026-10-04T10:00:00Z", "Missing"),
  ]);
  // A comes first: its child is the latest activity of all.
  assert.deepEqual(roots.map((n) => n.session.id), ["A", "Orphan", "B"]);
  assert.deepEqual(roots[0].children.map((n) => n.session.id), ["A child", "A older child"]);
});

test("a session's summary", () => {
  assert.equal(sessionSummary(s("x", "2026-10-01T10:00:00Z", "", 12, 3)), "12 points kept");
  assert.equal(sessionSummary(s("x", "2026-10-01T10:00:00Z", "", 1)), "1 point kept");
  assert.equal(sessionSummary(s("x", "2026-10-01T10:00:00Z", "", 0, 2)), "2 files");
  assert.equal(sessionSummary(s("x", "2026-10-01T10:00:00Z")), "Nothing kept yet");
});
