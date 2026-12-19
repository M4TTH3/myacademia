// A small router on the History API. The server answers every app URL with index.html.

import { useEffect, useState } from "react";
import { decode } from "./paths.ts";

const listeners = new Set<() => void>();

function emit() {
  for (const l of listeners) l();
}

window.addEventListener("popstate", emit);

export function navigate(url: string, opts: { replace?: boolean } = {}) {
  if (url === location.pathname + location.search + location.hash) return;
  if (opts.replace) history.replaceState(null, "", url);
  else history.pushState(null, "", url);
  emit();
}

export interface Location {
  path: string; // the pathname, still percent-encoded
  hash: string; // decoded, without "#"
}

function current(): Location {
  return { path: location.pathname, hash: decode(location.hash.slice(1)) };
}

export function useLocation(): Location {
  const [loc, setLoc] = useState(current);
  useEffect(() => {
    const l = () => setLoc((was) => {
      const now = current();
      return now.path === was.path && now.hash === was.hash ? was : now;
    });
    listeners.add(l);
    window.addEventListener("hashchange", l);
    // A child may have navigated before this effect ran (a redirect on first render).
    l();
    return () => {
      listeners.delete(l);
      window.removeEventListener("hashchange", l);
    };
  }, []);
  return loc;
}

/** Plain <a href="/…"> links navigate without a page load. Modified clicks, downloads, new tabs and /api/ go to the browser. */
export function interceptLinks(root: HTMLElement): () => void {
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = (e.target as Element).closest?.("a");
    if (!a || a.target || a.hasAttribute("download")) return;
    const href = a.getAttribute("href");
    if (!href || !href.startsWith("/") || href.startsWith("//") || href.startsWith("/api/")) return;
    e.preventDefault();
    const url = new URL(href, location.origin);
    if (url.pathname === location.pathname && url.hash) {
      history.pushState(null, "", href);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
      return;
    }
    navigate(href);
  };
  root.addEventListener("click", onClick);
  return () => root.removeEventListener("click", onClick);
}
