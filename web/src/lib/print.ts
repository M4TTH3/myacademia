// Printing a note. Slides are drawn only near the screen, so they are all drawn first.

import { useSyncExternalStore } from "react";
import { toast } from "../components/Toasts.tsx";

const PATIENCE_MS = 60_000;

// Slides take a while to draw, so the browser's own print command gets them as they are, and only the steps.
let printing: "" | "steps" | "all" = "";
let preparing = false;
const subscribers = new Set<() => void>();

function set(what: typeof printing) {
  printing = what;
  for (const fn of subscribers) fn();
}

function subscribe(fn: () => void) {
  subscribers.add(fn);
  return () => {
    subscribers.delete(fn);
  };
}

/** Whether every slide is to be drawn, for the printer. */
export const usePrinting = () => useSyncExternalStore(subscribe, () => printing === "all", () => false);

/** Whether every step is to be drawn, for the printer. */
export const usePrintingSteps = () => useSyncExternalStore(subscribe, () => printing !== "", () => false);

/** Prints the page once its slides and images are there. */
export async function printPage() {
  if (preparing) return;
  preparing = true;
  ready();
  set("all");
  const images = [...document.querySelectorAll<HTMLImageElement>(".prose img")];
  for (const i of images) i.loading = "eager";
  const waiting = () => document.querySelector(".prose .slide-frame:not([data-drawn=print])") || images.some((i) => !i.complete);
  if (waiting()) toast("Drawing the slides to print…");
  const until = Date.now() + PATIENCE_MS;
  while (waiting() && Date.now() < until) await new Promise((r) => setTimeout(r, 100));
  preparing = false;
  window.print();
}

// A printed note shows collapsed callouts open. They close again after, and the reader is where they were.
let opened: HTMLDetailsElement[] = [];
let places: [Element, number][] = [];

function ready() {
  if (!places.length) places = [...document.querySelectorAll(".main")].map((el) => [el, el.scrollTop]);
  const closed = [...document.querySelectorAll<HTMLDetailsElement>(".prose details.callout:not([open])")];
  for (const d of closed) d.open = true;
  opened.push(...closed);
}

/** Readies the page for the browser's own print command too. */
export function watchPrinting() {
  window.addEventListener("beforeprint", () => {
    ready();
    if (!printing) set("steps");
  });
  window.addEventListener("afterprint", () => {
    for (const d of opened) d.open = false;
    opened = [];
    set("");
    const back = places;
    places = [];
    setTimeout(() => {
      for (const [el, y] of back) el.scrollTop = y;
    });
  });
  window.addEventListener("keydown", (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== "p" || !document.querySelector(".prose .slide-frame")) return;
    e.preventDefault();
    printPage();
  });
}
