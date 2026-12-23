// Printing a note. Slides are drawn only near the screen, so they are all drawn first.

import { useSyncExternalStore } from "react";
import { toast } from "../components/Toasts.tsx";

const PATIENCE_MS = 60_000;

let printing = false;
let preparing = false;
const subscribers = new Set<() => void>();

function set(on: boolean) {
  printing = on;
  for (const fn of subscribers) fn();
}

function subscribe(fn: () => void) {
  subscribers.add(fn);
  return () => {
    subscribers.delete(fn);
  };
}

/** Whether every slide and step is to be drawn, for the printer. */
export const usePrinting = () => useSyncExternalStore(subscribe, () => printing, () => printing);

/** Prints the page once its slides and images are there. */
export async function printPage() {
  if (preparing) return;
  preparing = true;
  openCallouts();
  set(true);
  const images = [...document.querySelectorAll<HTMLImageElement>(".prose img")];
  for (const i of images) i.loading = "eager";
  const waiting = () => document.querySelector(".prose .slide-frame:not([data-drawn=print])") || images.some((i) => !i.complete);
  if (waiting()) toast("Drawing the slides to print…");
  const until = Date.now() + PATIENCE_MS;
  while (waiting() && Date.now() < until) await new Promise((r) => setTimeout(r, 100));
  preparing = false;
  window.print();
}

// A printed note shows collapsed callouts open. They close again after.
let opened: HTMLDetailsElement[] = [];

function openCallouts() {
  const closed = [...document.querySelectorAll<HTMLDetailsElement>(".prose details.callout:not([open])")];
  for (const d of closed) d.open = true;
  opened.push(...closed);
}

/** Readies the page for the browser's own print command too. */
export function watchPrinting() {
  window.addEventListener("beforeprint", () => {
    openCallouts();
    set(true); // so steps are all drawn
  });
  window.addEventListener("afterprint", () => {
    for (const d of opened) d.open = false;
    opened = [];
    set(false);
  });
  window.addEventListener("keydown", (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== "p" || !document.querySelector(".prose .slide-frame")) return;
    e.preventDefault();
    printPage();
  });
}
