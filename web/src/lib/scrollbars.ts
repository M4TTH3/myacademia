// Scrollbars are hidden until they are of use (app.css): what is being scrolled is marked, and so is what
// has the pointer on its bar.

const PAUSE_MS = 1000;

const timers = new WeakMap<Element, ReturnType<typeof setTimeout>>();
let over: Element | null = null; // the pointer is on its bar

function show(el: Element) {
  el.setAttribute("data-scrolling", "");
  clearTimeout(timers.get(el));
  timers.set(el, setTimeout(() => {
    if (el !== over) el.removeAttribute("data-scrolling");
  }, PAUSE_MS));
}

function point(el: Element | null) {
  if (el === over) return;
  const left = over;
  over = el;
  for (const e of [left, el]) if (e) show(e);
}

/** Whether a point in el is on its scrollbar: what is left of its box beside the inside and the borders. */
function onBar(el: HTMLElement, x: number, y: number): boolean {
  if (!el.clientWidth) return false; // inline
  const { right, bottom } = el.getBoundingClientRect();
  const wide = el.offsetWidth - el.clientWidth - 2 * el.clientLeft;
  const high = el.offsetHeight - el.clientHeight - 2 * el.clientTop;
  return (wide > 0 && x >= right - el.clientLeft - wide) || (high > 0 && y >= bottom - el.clientTop - high);
}

export function watchScrollbars() {
  document.addEventListener("scroll", (e) => {
    show(e.target instanceof Element ? e.target : document.documentElement);
  }, { capture: true, passive: true });
  document.addEventListener("pointermove", (e) => {
    const el = e.target;
    point(e.pointerType === "mouse" && el instanceof HTMLElement && onBar(el, e.clientX, e.clientY) ? el : null);
  }, { passive: true });
  document.documentElement.addEventListener("pointerleave", () => point(null));
}
