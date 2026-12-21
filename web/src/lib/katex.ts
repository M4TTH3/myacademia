// KaTeX builds a tree and then the DOM from it. A few nodes, SVG and MathML, carry their
// style as an attribute, which the CSP blocks. Those styles are set through the style
// object instead, which it allows.

import type { KatexOptions } from "katex";

// KNode is a node of KaTeX's tree.
export type KNode = { attributes?: Record<string, string>; children?: KNode[]; toNode(): Node; toMarkup(): string };

// Internal is the KaTeX call that returns the tree. It is exported but not typed.
export type Internal = { __renderToDomTree(tex: string, options: KatexOptions): KNode };

// Defining a macro is refused: one a few hundred bytes long can expand for a minute.
const definers = ["\\def", "\\gdef", "\\edef", "\\xdef", "\\let", "\\futurelet", "\\global", "\\newcommand", "\\renewcommand", "\\providecommand"];

/** KaTeX's options for a note's math. */
export const options = {
  throwOnError: true, // KaTeX's own error span uses a style attribute
  strict: "ignore" as const,
  trust: false, // no \href, \includegraphics or \htmlStyle from a note
  maxExpand: 1000,
  maxSize: 20, // ems, for \rule, \kern and the like
  macros: Object.fromEntries(definers.map((m) => [m, "\\macrosAreOff"])),
};

const mark = "data-katex-style";

// moveStyles renames each style attribute in the tree, so toNode sets it as data.
export function moveStyles(n: KNode): void {
  if (n.attributes && "style" in n.attributes) {
    n.attributes[mark] = n.attributes.style;
    delete n.attributes.style;
  }
  for (const c of n.children ?? []) moveStyles(c);
}

// applyStyles sets each moved style under root through the style object.
export function applyStyles(root: Element): void {
  for (const el of root.querySelectorAll<HTMLElement | SVGElement | MathMLElement>(`[${mark}]`)) {
    el.style.cssText = el.getAttribute(mark) ?? "";
    el.removeAttribute(mark);
  }
}

// render draws tex into el.
export function render(katex: Internal, tex: string, el: Element, options: KatexOptions): void {
  const tree = katex.__renderToDomTree(tex, options);
  moveStyles(tree);
  el.replaceChildren(tree.toNode());
  applyStyles(el);
}
