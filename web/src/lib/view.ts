// The part of a pane the reader sees.

/** The top of what the reader sees: below the page's sticky bar. */
export function viewTop(scroller: HTMLElement): number {
  const bar = scroller.querySelector<HTMLElement>(":scope > .bar-top");
  return scroller.getBoundingClientRect().top + (bar?.offsetHeight ?? 0);
}

/** Calls fn when el gets wider or narrower, before that is painted. */
export function onWidth(el: HTMLElement, fn: () => void): () => void {
  let width = el.clientWidth;
  const ro = new ResizeObserver(() => {
    if (el.clientWidth === width) return;
    width = el.clientWidth;
    fn();
  });
  ro.observe(el);
  return () => ro.disconnect();
}

/** The lines from line on that tell a place in a note from others. */
export const linesAt = (lines: string[], line: number): string[] => lines.slice(line - 1, line + 2);

/** Where the place that read text is now, after lines were added or taken away above it: the nearest one
 * that reads the same, or only starts the same. */
export function lineNow(lines: string[], line: number, text: string[]): number {
  for (const n of [text.length, 1]) {
    let best = 0;
    lines.forEach((_, i) => {
      const same = text.slice(0, n).every((t, k) => lines[i + k] === t);
      if (same && (!best || Math.abs(i + 1 - line) < Math.abs(best - line))) best = i + 1;
    });
    if (best) return best;
  }
  return line;
}
