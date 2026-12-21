import assert from "node:assert/strict";
import { test } from "node:test";
import { LinkIndex } from "../lib/links.ts";
import { maxShown, shownIn } from "./budget.ts";
import { parse } from "./parse.ts";

const links = new LinkIndex(["Notes/a.md", "Notes/b.md", "Notes/deck.pdf", "Notes/pic.png"]);
const shown = (text: string) => shownIn(parse(text).tokens, links, "Notes/n.md").size;

test("a note draws its first maxShown note embeds", () => {
  assert.equal(shown("{embed}`a`\n\n![b](b.md)"), 2);
  assert.equal(shown("{embed}`a` ".repeat(maxShown + 5)), maxShown);
  assert.equal(shown("![x](a.md) ".repeat(maxShown + 5)), maxShown);
});

test("and its first maxShown schedule lists", () => {
  assert.equal(shown("```{schedule:list}\n```\n\n".repeat(maxShown + 5)), maxShown);
  // Course info blocks are cheap and do not count.
  assert.equal(shown("```{schedule:info}\n```\n\n".repeat(maxShown) + "```{schedule:list}\n```\n"), 1);
});

test("the two budgets are apart, and other embeds are not counted", () => {
  const text = "```{schedule:list}\n```\n\n".repeat(maxShown) + "{embed}`a` ".repeat(maxShown) + "{embed}`deck.pdf` {embed}`pic.png` {embed}`missing`";
  assert.equal(shown(text), 2 * maxShown);
  assert.equal(shown("{embed}`deck.pdf` ![p](pic.png) [a](a.md) {link}`a` ![w](https://example.com/a.md)"), 0);
});
