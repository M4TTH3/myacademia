import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";
import { draftOf, dropDraft, keepDraft } from "./drafts.ts";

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

test("full storage keeps the last draft that fitted", () => {
  keepDraft("a.md", "first", "h");
  full = true;
  keepDraft("a.md", "second", "h");
  assert.equal(draftOf("a.md")?.text, "first");
});

test("a damaged entry is no draft", () => {
  for (const raw of ["", "{", "null", '"x"', '{"text":1,"base":"h","at":"t"}', '{"text":"x"}']) {
    box.set("draft:a.md", raw);
    assert.equal(draftOf("a.md"), null);
  }
});
