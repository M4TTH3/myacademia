// PDFs through pdf.js, loaded on first use. A deck is opened once and shared by every view of it.
// One worker serves every deck: pdf.js would start a new one per document otherwise.

import type { PDFDocumentLoadingTask, PDFDocumentProxy, RenderTask, TextLayer } from "pdfjs-dist";
import workerUrl from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import { lazyModule } from "./lazy.ts";
import { rawUrl } from "./paths.ts";

const pdfjs = lazyModule(() => import("pdfjs-dist").then((m) => {
  m.GlobalWorkerOptions.workerSrc = workerUrl;
  return { getDocument: m.getDocument, TextLayer: m.TextLayer, worker: new m.PDFWorker() };
}));

interface Deck {
  doc: Promise<PDFDocumentProxy>;
  users: number;
  stale: boolean;
  destroy: () => void;
}

const decks = new Map<string, Deck>(); // least recently used first
const KEEP = 4; // decks kept open while nothing shows them

function load(path: string): Deck {
  let task: PDFDocumentLoadingTask | undefined;
  let gone = false;
  const deck: Deck = {
    users: 0,
    stale: false,
    doc: pdfjs.load().then(({ getDocument, worker }) => {
      if (gone) throw new Error("closed");
      task = getDocument({
        url: rawUrl(path),
        worker,
        // Copied next to the app at build time (vite.config.ts), so nothing comes from a CDN.
        cMapUrl: "/pdfjs/cmaps/",
        cMapPacked: true,
        standardFontDataUrl: "/pdfjs/standard_fonts/",
        wasmUrl: "/pdfjs/wasm/",
        // WebAssembly would need 'wasm-unsafe-eval' in the CSP, so the JavaScript decoders are used.
        useWasm: false,
        // Fetch only the byte ranges the visible pages need.
        disableAutoFetch: true,
        disableStream: true,
        enableXfa: false,
      });
      return task.promise;
    }),
    destroy: () => {
      if (gone) return;
      gone = true;
      task?.destroy().catch(() => {});
    },
  };
  // A deck that failed is not kept, so the next view tries again.
  deck.doc.catch(() => drop(path, deck));
  return deck;
}

function drop(path: string, deck: Deck) {
  if (decks.get(path) === deck) decks.delete(path);
  deck.stale = true;
  if (!deck.users) deck.destroy();
}

/** Opens the deck at path. Call close when nothing shows it any more. */
export function openPdf(path: string): { doc: Promise<PDFDocumentProxy>; close: () => void } {
  const deck = decks.get(path) ?? load(path);
  decks.delete(path);
  decks.set(path, deck);
  deck.users++;
  let open = true;
  return {
    doc: deck.doc,
    close: () => {
      if (!open) return;
      open = false;
      deck.users--;
      if (deck.stale && !deck.users) deck.destroy();
      const idle = [...decks].filter(([, d]) => !d.users);
      for (const [p, d] of idle.slice(0, Math.max(0, idle.length - KEEP))) drop(p, d);
    },
  };
}

/** Drops decks that changed on the server, or every deck, so the next view reloads them. */
export function forgetPdf(path?: string) {
  for (const [p, d] of decks) if (path === undefined || p === path) drop(p, d);
}

/** Draws one page into canvas, width pixels wide. */
export async function drawPage(doc: PDFDocumentProxy, n: number, canvas: HTMLCanvasElement, width: number,
  onTask: (t: RenderTask) => void): Promise<void> {
  const page = await doc.getPage(n);
  const base = page.getViewport({ scale: 1 });
  const viewport = page.getViewport({ scale: width / base.width });
  canvas.width = Math.floor(viewport.width);
  canvas.height = Math.floor(viewport.height);
  const task = page.render({ canvas, viewport });
  onTask(task);
  await task.promise;
}

/** Lays the text of a page over its drawing, unseen, to select and copy. box fills the drawing. Returns how to take it away. */
export function layText(doc: PDFDocumentProxy, n: number, box: HTMLElement): () => void {
  let gone = false;
  let layer: TextLayer | undefined;
  let size: ResizeObserver | undefined;
  (async () => {
    const [{ TextLayer }, page] = await Promise.all([pdfjs.load(), doc.getPage(n)]);
    if (gone) return;
    const base = page.getViewport({ scale: 1 });
    const frame = box.parentElement!;
    const scale = () => frame.clientWidth / base.width;
    // The text is sized from this, so it follows the drawing when the pane is resized.
    size = new ResizeObserver(() => box.style.setProperty("--total-scale-factor", String(scale())));
    size.observe(frame);
    layer = new TextLayer({ textContentSource: page.streamTextContent(), container: box, viewport: page.getViewport({ scale: scale() }) });
    await layer.render();
  })().catch(() => {}); // the drawing is still there to read
  return () => {
    gone = true;
    size?.disconnect();
    layer?.cancel();
    box.replaceChildren();
  };
}

/** Width over height of a page. */
export async function pageRatio(doc: PDFDocumentProxy, n: number): Promise<number> {
  const v = (await doc.getPage(n)).getViewport({ scale: 1 });
  return v.width / v.height;
}
