// PDF pages drawn only near the screen, their bitmaps dropped again far from it.

import type { PDFDocumentProxy, RenderTask } from "pdfjs-dist";
import { forwardRef, useContext, useEffect, useImperativeHandle, useRef, useState } from "react";
import { ScrollRoot } from "../app/context.tsx";
import { drawPage, layText, openPdf, pageRatio } from "../lib/pdf.ts";
import { usePrinting } from "../lib/print.ts";
import { onWidth, viewTop } from "../lib/view.ts";

/** A place in a deck: the page at the top of the view, and how much of it is past. */
export interface PageTop {
  page: number;
  off: number;
}

const PRINT_WIDTH = 1200; // pixels, about 160 to the inch on paper

/** The deck at path. A new version reopens it. */
export function usePdf(path: string, version = 0) {
  const [state, setState] = useState<{ doc: PDFDocumentProxy | null; error: string }>({ doc: null, error: "" });
  useEffect(() => {
    let live = true;
    setState({ doc: null, error: "" });
    const deck = openPdf(path);
    deck.doc.then(
      (doc) => live && setState({ doc, error: "" }),
      () => live && setState({ doc: null, error: "This PDF could not be opened." }),
    );
    return () => {
      live = false;
      deck.close();
    };
  }, [path, version]);
  return state;
}

interface PageProps {
  doc: PDFDocumentProxy | null;
  n: number;
  ratio?: number; // a guess until the page's own size is known
  error?: string;
  label?: string;
  text?: boolean; // its text can be selected
}

/** One page on a white sheet, sized before it is drawn so nothing jumps. */
export function PdfPage({ doc, n, ratio: guess = 16 / 9, error, label, text }: PageProps) {
  const root = useContext(ScrollRoot);
  const frame = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const words = useRef<HTMLDivElement>(null);
  const [ratio, setRatio] = useState(guess);
  const [near, setNear] = useState(false);
  const printing = usePrinting() && !text; // only slides in a note are printed
  const [problem, setProblem] = useState("");

  useEffect(() => {
    if (!doc) return;
    if (n < 1 || n > doc.numPages) {
      setProblem(`There is no page ${n}: this PDF has ${doc.numPages} page${doc.numPages === 1 ? "" : "s"}.`);
      return;
    }
    setProblem("");
    let live = true;
    pageRatio(doc, n).then((r) => live && setRatio(r), () => {});
    return () => {
      live = false;
    };
  }, [doc, n]);

  // Near means within a screen of the visible part of the scroll container.
  useEffect(() => {
    const el = frame.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => setNear(e.isIntersecting), { root, rootMargin: "100% 0px" });
    io.observe(el);
    return () => io.disconnect();
  }, [root]);

  useEffect(() => {
    const c = canvas.current;
    const box = frame.current;
    if (!c || !box) return;
    const drawn = () => {
      box.dataset.drawn = printing ? "print" : "screen";
    };
    if (problem || error) return drawn();
    if (!doc) return;
    if (!near && !printing) {
      // Free the bitmap. The frame keeps its size.
      c.width = 0;
      c.height = 0;
      return;
    }
    let task: RenderTask | null = null;
    let live = true;
    const width = printing ? PRINT_WIDTH : Math.max(box.clientWidth, 200) * Math.min(window.devicePixelRatio || 1, 2);
    drawPage(doc, n, c, width, (t) => { task = t; }).then(() => live && drawn(), (e) => {
      if (live && e?.name !== "RenderingCancelledException") setProblem("This page could not be drawn.");
    });
    return () => {
      live = false;
      task?.cancel();
      delete box.dataset.drawn;
    };
  }, [doc, n, near, printing, problem, error]);

  useEffect(() => {
    if (doc && near && !problem && words.current) return layText(doc, n, words.current);
  }, [doc, n, near, problem]);

  const note = error || problem;
  return (
    <div className="slide-frame" ref={frame} style={{ aspectRatio: String(ratio) }} aria-label={label} role={label ? "group" : undefined}>
      <canvas ref={canvas} />
      {text && <div className="page-text" ref={words} />}
      {note && <span className="pdf-note">{note}</span>}
    </div>
  );
}

export interface PdfPagesHandle {
  goTo: (page: number, smooth?: boolean) => void;
  top: () => PageTop | null; // null until the pages are there
}

interface PagesProps {
  path: string;
  version?: number;
  page: number;
  off?: number; // opens it this far past the top of page
  onPage?: (n: number, total: number) => void;
}

/** Every page of a deck, one under another, opening at page. */
export const PdfPages = forwardRef<PdfPagesHandle, PagesProps>(
  function PdfPages({ path, version, page, off, onPage }, ref) {
    const { doc, error } = usePdf(path, version);
    const root = useContext(ScrollRoot);
    const list = useRef<HTMLDivElement>(null);
    const [ratio, setRatio] = useState(16 / 9);
    const [ready, setReady] = useState(false);

    const goTo = (n: number, smooth = false) => {
      const el = list.current?.children[n - 1] as HTMLElement | undefined;
      el?.scrollIntoView({ block: "start", behavior: smooth ? "smooth" : "auto" });
    };
    const top = (): PageTop | null => {
      if (!root || !list.current) return null;
      const y = viewTop(root);
      const boxes = [...list.current.children].map((k) => k.getBoundingClientRect());
      const i = boxes.findIndex((r) => r.bottom > y);
      return i < 0 ? null : { page: i + 1, off: (y - boxes[i].top) / boxes[i].height };
    };
    const goToTop = (t: PageTop) => {
      const r = list.current?.children[t.page - 1]?.getBoundingClientRect();
      if (r && root) root.scrollTop += r.top + t.off * r.height - viewTop(root);
    };
    useImperativeHandle(ref, () => ({ goTo, top }));

    useEffect(() => {
      setReady(false);
      if (!doc) return;
      let live = true;
      pageRatio(doc, 1).then((r) => {
        if (!live) return;
        setRatio(r);
        setReady(true);
      }, () => live && setReady(true));
      return () => {
        live = false;
      };
    }, [doc]);

    // Open at the page asked for once the placeholders have their size.
    // Opening at page 1 needs no scroll, which keeps what is above the deck in view.
    const opened = useRef(false);
    useEffect(() => {
      if (!ready) return;
      if (!opened.current && off !== undefined) requestAnimationFrame(() => goToTop({ page, off }));
      else if (opened.current || page > 1) requestAnimationFrame(() => goTo(page));
      opened.current = true;
    }, [ready, page]);

    // The page being read is the one filling most of the view, the first one on a tie.
    useEffect(() => {
      const box = list.current;
      if (!doc || !ready || !box || !onPage) return;
      let frame = 0;
      const measure = () => {
        frame = 0;
        const view = root ? root.getBoundingClientRect() : { top: 0, bottom: innerHeight };
        let best = -1;
        let most = 0;
        [...box.children].forEach((k, i) => {
          const r = k.getBoundingClientRect();
          const h = Math.min(r.bottom, view.bottom) - Math.max(r.top, view.top);
          if (h > most + 1) [best, most] = [i, h];
        });
        if (best >= 0) onPage(best + 1, doc.numPages);
      };
      const onScroll = () => {
        if (!frame) frame = requestAnimationFrame(measure);
      };
      (root ?? window).addEventListener("scroll", onScroll, { passive: true });
      onPage(page, doc.numPages);
      return () => {
        cancelAnimationFrame(frame);
        (root ?? window).removeEventListener("scroll", onScroll);
      };
    }, [doc, ready, root]);

    // Narrower or wider, as when a second pane opens, the pages change height: keep the same one in view.
    useEffect(() => {
      if (!ready || !root) return;
      let seen: PageTop | null = null;
      let width = root.clientWidth;
      const look = () => {
        // The browser scrolls as the width changes, before the pages are put right below.
        if (root.clientWidth === width) seen = root.scrollTop < 4 ? null : top();
      };
      let timer: ReturnType<typeof setTimeout> | undefined;
      const onScroll = () => {
        timer ??= setTimeout(() => {
          timer = undefined;
          look();
        }, 100);
      };
      look();
      root.addEventListener("scroll", onScroll, { passive: true });
      const stop = onWidth(root, () => {
        width = root.clientWidth;
        if (seen) goToTop(seen);
      });
      return () => {
        clearTimeout(timer);
        root.removeEventListener("scroll", onScroll);
        stop();
      };
    }, [ready, root]);

    if (error) return <div className="pdf-pages"><PdfPage doc={null} n={1} error={error} /></div>;
    if (!doc || !ready) return <div className="loading">Opening the PDF…</div>;
    return (
      <div className="pdf-pages" ref={list}>
        {Array.from({ length: doc.numPages }, (_, i) => (
          <PdfPage key={i} doc={doc} n={i + 1} ratio={ratio} label={`Page ${i + 1}`} text />
        ))}
      </div>
    );
  },
);
