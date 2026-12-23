// A page with scripts of its own, such as a slider that moves a curve. It runs in a frame the server
// seals off (internal/server/demo.go). All it can tell this page is how tall it is.

import { useEffect, useMemo, useRef, useState } from "react";
import { touches, useVaultEvents } from "../lib/events.ts";
import { demoUrl } from "../lib/paths.ts";

const minHeight = 40;
// Past this it scrolls (internal/server/demo.html).
const maxHeight = 1200;

/** Tells a demo the theme. Its origin is opaque, so it has no name to send to. */
const paint = (frame: HTMLIFrameElement | null) => frame?.contentWindow?.postMessage({ theme: theme() }, "*");
const theme = () => (document.documentElement.dataset.theme === "dark" ? "dark" : "light");

export function Demo({ path, title }: { path: string; title: string }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(320);
  // A new file, or an edit, starts it again. A new theme or a lost connection does not, as that would
  // undo what the reader did in it.
  const [version, setVersion] = useState(0);
  useVaultEvents((e) => {
    if (e.type === "change" && touches(e.change, path)) setVersion((v) => v + 1);
  });

  useEffect(() => {
    const sized = (e: MessageEvent) => {
      if (e.source !== frame.current?.contentWindow) return;
      const h: unknown = e.data?.demoHeight;
      if (typeof h === "number" && Number.isFinite(h)) setHeight(Math.min(Math.max(h, minHeight), maxHeight));
    };
    const themed = new MutationObserver(() => paint(frame.current));
    window.addEventListener("message", sized);
    themed.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    return () => {
      window.removeEventListener("message", sized);
      themed.disconnect();
    };
  }, []);

  const src = useMemo(() => demoUrl(path, theme()), [path, version]);
  // Never allow-same-origin: with it a demo could act as the reader.
  return (
    <iframe key={src + version} ref={frame} className="demo" src={src} sandbox="allow-scripts" title={title} loading="lazy"
      style={{ height }} onLoad={(e) => paint(e.currentTarget)} />
  );
}
