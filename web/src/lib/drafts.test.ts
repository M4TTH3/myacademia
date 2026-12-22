import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";
import { draftOf, dropDraft, keepDraft, lasts, moveDrafts } from "./drafts.ts";

const box = new Map<string, string>();
let full = false;
Object.defineProperty(globalThis, "localStorage", {
  configurable: true,
  value: {
    getItem: (k: string) => box.get(k) ?? null,
    setItem: (k: string, v: string) => {
      if (full) throw new Error("QuotaExceededError");
      box.set(k, v);
    },
    removeItem: (k: string) => box.delete(k),
    key: (i: number) => [...box.keys()][i] ?? null,
    get length() {
      return box.size;
    },
  },
});

beforeEach(() => {
  box.clear();
  full = false;
});

test("a draft is kept exactly, per note, until it is dropped", () => {
  keepDraft("A/one.md", "a\r\nb  \n", "h1");
  keepDraft("A/two.md", "", "h2");
  assert.equal(draftOf("A/one.md")?.text, "a\r\nb  \n");
  assert.equal(draftOf("A/one.md")?.base, "h1");
  assert.equal(draftOf("A/two.md")?.text, "");
  dropDraft("A/one.md");
  assert.equal(draftOf("A/one.md"), null);
  assert.equal(draftOf("A/two.md")?.base, "h2");
});

test("text the storage refuses is held until the page closes", () => {
  keepDraft("a.md", "first", "h");
  assert.ok(lasts("a.md"));
  full = true;
  keepDraft("a.md", "second", "h");
  assert.equal(draftOf("a.md")?.text, "second");
  assert.ok(!lasts("a.md"));
  assert.match(box.get("draft:a.md") ?? "", /first/);
  moveDrafts("a.md", "b.md");
  assert.equal(draftOf("a.md"), null);
  assert.equal(draftOf("b.md")?.text, "second");
  full = false;
  keepDraft("b.md", "third", "h");
  assert.ok(lasts("b.md"));
  dropDraft("b.md");
  assert.equal(draftOf("b.md"), null);
});

test("drafts follow a move, and none is written over", () => {
  for (const p of ["A/one.md", "A/deep/two.md", "AB.md", "C/taken.md", "A/taken.md"]) keepDraft(p, p, "h");
  box.set("other", "x");
  moveDrafts("A", "C");
  assert.deepEqual([...box.keys()].sort(), ["draft:A/taken.md", "draft:AB.md", "draft:C/deep/two.md", "draft:C/one.md", "draft:C/taken.md", "other"]);
  assert.equal(draftOf("C/one.md")?.text, "A/one.md");
  assert.equal(draftOf("C/taken.md")?.text, "C/taken.md");
  moveDrafts("AB.md", "new.md");
  assert.equal(draftOf("new.md")?.text, "AB.md");
});

test("a damaged entry is no draft", () => {
  for (const raw of ["", "{", "null", '"x"', '{"text":1,"base":"h","at":"t"}', '{"text":"x"}']) {
    box.set("draft:a.md", raw);
    assert.equal(draftOf("a.md"), null);
  }
});
