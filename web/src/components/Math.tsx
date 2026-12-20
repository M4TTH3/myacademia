// KaTeX, loaded on first use. katex.render sets styles through the style object, which the CSP
// allows. renderToString would emit style attributes, which it blocks.

import { useLayoutEffect, useRef, type RefObject } from "react";
import { lazyModule, useModule } from "../lib/lazy.ts";

const katexLib = lazyModule(() =>
  Promise.all([import("katex"), import("katex/dist/katex.min.css")]).then(([m]) => m.default));

const options = {
  throwOnError: true, // KaTeX's own error span uses a style attribute
  strict: "ignore" as const,
  trust: false, // no \href, \includegraphics or \htmlStyle from a note
  maxExpand: 1000,
};

export function TeX({ tex, display, line }: { tex: string; display: boolean; line?: number }) {
  const ref = useRef<HTMLElement>(null);
  const katex = useModule(katexLib);
  useLayoutEffect(() => {
    const el = ref.current!;
    if (katex === undefined) return;
    try {
      if (!katex) throw new Error("KaTeX could not be loaded. Reload the page.");
      katex.render(tex, el, { ...options, displayMode: display });
      el.classList.remove("math-error");
      el.removeAttribute("title");
    } catch (e) {
      el.textContent = display ? `$$${tex}$$` : `$${tex}$`;
      el.classList.add("math-error");
      el.title = e instanceof Error ? e.message : "This LaTeX could not be drawn.";
    }
  }, [katex, tex, display]);
  return display
    ? <div className="math-display" data-line={line} ref={ref as RefObject<HTMLDivElement>} />
    : <span className="math" ref={ref as RefObject<HTMLSpanElement>} />;
}
