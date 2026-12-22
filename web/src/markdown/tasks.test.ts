import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import type { Token } from "markdown-it";
import { parse } from "./parse.ts";
import type { TaskInfo } from "./syntax.ts";
import { setTask, today } from "./tasks.ts";

const src = "# Due\n\n- [ ] A4 Graph Algorithms {due}`2026-11-04`\n- [x] A1 MapReduce {due}`2026-10-05` {done}`2026-10-05`\n";

test("ticking adds the done date", () => {
  assert.equal(setTask(src, 2, true, "2026-11-03"),
    "# Due\n\n- [x] A4 Graph Algorithms {due}`2026-11-04` {done}`2026-11-03`\n- [x] A1 MapReduce {due}`2026-10-05` {done}`2026-10-05`\n");
});

test("unticking removes it", () => {
  assert.equal(setTask(src, 3, false, "2026-11-03"),
    "# Due\n\n- [ ] A4 Graph Algorithms {due}`2026-11-04`\n- [ ] A1 MapReduce {due}`2026-10-05`\n");
});

test("ticking twice keeps one date", () => {
  assert.equal(setTask("- [x] a {done}`2026-01-01` {done}`2026-01-02`", 0, true, "2026-01-03"), "- [x] a {done}`2026-01-03`");
});

test("a date the line would swallow is left out", () => {
  assert.equal(setTask("- [ ] a `b", 0, true, "2026-01-02"), "- [x] a `b");
});

test("other lines and line endings are untouched", () => {
  const crlf = "a\r\n- [ ] one\r\n  trailing  \r\n";
  assert.equal(setTask(crlf, 1, true, "2026-01-02"), "a\r\n- [x] one {done}`2026-01-02`\r\n  trailing  \r\n");
  assert.equal(setTask("> - [ ] quoted\n", 0, true, "2026-01-02"), "> - [x] quoted {done}`2026-01-02`\n");
  assert.equal(setTask("1. [ ] numbered", 0, true, "2026-01-02"), "1. [x] numbered {done}`2026-01-02`");
  assert.equal(setTask("- - [ ] nested", 0, true, "2026-01-02"), "- - [x] nested {done}`2026-01-02`");
  assert.equal(setTask("1. > - [x] deep {done}`2026-01-01`", 0, false, "2026-01-02"), "1. > - [ ] deep");
  assert.equal(setTask("- [ ] [x] box in title", 0, true, "2026-01-02"), "- [x] [x] box in title {done}`2026-01-02`");
  assert.equal(setTask(src, 0, true, "2026-01-02"), null);
  assert.equal(setTask(src, 99, true, "2026-01-02"), null);
});

test("a lone \\r ends a line, as it does for markdown-it", () => {
  assert.equal(setTask("a\r- [ ] one\rb", 1, true, "2026-01-02"), "a\r- [x] one {done}`2026-01-02`\rb");
});

test("today is the local date", () => {
  assert.equal(today(new Date(2026, 0, 5, 23, 59)), "2026-01-05");
});

// The cases the server's tasks are tested against, in internal/schedule/ticks_test.go.
interface Tick { name: string; src: string; done?: boolean; ticked?: string; unticked?: string }
const ticks: Tick[] = JSON.parse(readFileSync(new URL("../../../internal/schedule/testdata/ticks.json", import.meta.url), "utf8"));

for (const c of ticks) test("as on the server: " + c.name, () => {
  assert.equal(setTask(c.src, 0, true, "2026-11-03"), c.ticked ?? null);
  assert.equal(setTask(c.src, 0, false, "2026-11-03"), c.unticked ?? null);
  const flat = (ts: Token[]): Token[] => ts.flatMap((t) => [t, ...(t.children ? flat(t.children) : [])]);
  const task = flat(parse(c.src).tokens).map((t) => (t.meta as { task?: TaskInfo } | null)?.task).find((t) => typeof t === "object");
  assert.equal(task?.checked, c.done);
});
