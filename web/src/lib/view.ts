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
