// KaTeX, loaded on first use and drawn by lib/katex.ts, which keeps its styles within the
// CSP. renderToString would emit style attributes, which the CSP blocks.

import { useLayoutEffect, useRef, type RefObject } from "react";
import { options, render, type Internal } from "../lib/katex.ts";
import { lazyModule, useModule } from "../lib/lazy.ts";

const katexLib = lazyModule(() =>
  Promise.all([import("katex"), import("katex/dist/katex.min.css")]).then(([m]) => m.default));

export function TeX({ tex, display, line }: { tex: string; display: boolean; line?: number }) {
  const ref = useRef<HTMLElement>(null);
  const katex = useModule(katexLib);
  useLayoutEffect(() => {
    const el = ref.current!;
    if (katex === undefined) return;
    try {
      if (!katex) throw new Error("KaTeX could not be loaded. Reload the page.");
      render(katex as unknown as Internal, tex, el, { ...options, displayMode: display });
      el.classList.remove("math-error");
      el.removeAttribute("title");
    } catch (e) {
      el.textContent = tex;
      el.classList.add("math-error");
      el.title = e instanceof Error ? e.message : "This LaTeX could not be drawn.";
    }
  }, [katex, tex, display]);
  return display
    ? <div className="math-display" data-line={line} ref={ref as RefObject<HTMLDivElement>} />
    : <span className="math" ref={ref as RefObject<HTMLSpanElement>} />;
}
