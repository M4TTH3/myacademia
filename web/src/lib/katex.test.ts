import assert from "node:assert/strict";
import { test } from "node:test";
import katex from "katex";
import { moveStyles, options, type Internal } from "./katex.ts";

// A tall brace and \oiint are SVG with a style, \pmb and \fcolorbox MathML with one.
const tex = String.raw`\left\{\begin{matrix}a\\b\\c\\d\\e\\f\end{matrix}\right. \oiint \pmb{x} \fcolorbox{red}{blue}{y}`;
const styled = /<(svg|mstyle|mpadded)\b[^>]*\sstyle=/;

test("no SVG or MathML node keeps a style attribute", () => {
  const tree = (katex as unknown as Internal).__renderToDomTree(tex, { displayMode: true, throwOnError: true });
  assert.match(tree.toMarkup(), styled);
  moveStyles(tree);
  const html = tree.toMarkup();
  assert.doesNotMatch(html, styled);
  assert.match(html, /<svg\b[^>]*data-katex-style="width:/);
  assert.match(html, /<mstyle\b[^>]*data-katex-style="text-shadow:/);
  assert.match(html, /<mpadded\b[^>]*data-katex-style="border:/);
});

test("a macro cannot be defined, so none can expand for minutes", () => {
  const hostile = String.raw`\def\a#1{` + "#1".repeat(100) + String.raw`}\a{\a{` + "x".repeat(40) + "}}";
  for (const tex of [hostile, String.raw`\newcommand{\b}{x}\b`, String.raw`\let\c=x`, String.raw`\global\def\d{x}`]) {
    const start = performance.now();
    assert.throws(() => katex.renderToString(tex, options), /macrosAreOff/);
    assert.ok(performance.now() - start < 1000, tex);
  }
  assert.doesNotThrow(() => katex.renderToString(String.raw`\frac{a}{b} \operatorname{rank}(A) \mathbb{R}^n`, options));
});
