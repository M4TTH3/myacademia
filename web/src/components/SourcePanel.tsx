// The PDF a slide comes from, open at its page (prototype #source). Full screen on a phone.

import { useEffect, useRef, useState } from "react";
import { ScrollRoot, type SourceRef } from "../app/context.tsx";
import { affects, useVaultEvents } from "../lib/events.ts";
import { baseName, fileUrl } from "../lib/paths.ts";
import { Icon } from "./Icon.tsx";
import { PdfPages, type PdfPagesHandle } from "./Pdf.tsx";

/** onPage hears the page being read. */
export function SourcePanel({ source, onClose, onPage }: { source: SourceRef; onClose: () => void; onPage: (n: number) => void }) {
  const [body, setBody] = useState<HTMLDivElement | null>(null);
  const [page, setPage] = useState(source.page);
  const [total, setTotal] = useState(0);
  const [version, setVersion] = useState(0);
  const pages = useRef<PdfPagesHandle>(null);
  const close = useRef<HTMLButtonElement>(null);

  useEffect(() => close.current?.focus(), []);
  // Opening the same deck again goes back to the slide's page.
  useEffect(() => pages.current?.goTo(source.page), [source]);
  useVaultEvents((e) => {
    if (affects(e, source.path)) setVersion((v) => v + 1);
  });

  return (
    <aside className="source" aria-label="Source">
      <div className="source-head">
        <strong title={source.path}>{baseName(source.path)}</strong>
        {total > 0 && <span className="faint num">page {page} of {total}</span>}
        <div className="bar-actions">
          <a className="btn icon-btn" href={fileUrl(source.path, page > 1 ? "page=" + page : "")} aria-label="Open in the PDF viewer" title="Open in the PDF viewer">
            <Icon name="external" />
          </a>
          <button className="btn icon-btn" type="button" aria-label="Previous page" disabled={page <= 1}
            onClick={() => pages.current?.goTo(page - 1, true)}><Icon name="left" /></button>
          <button className="btn icon-btn" type="button" aria-label="Next page" disabled={total > 0 && page >= total}
            onClick={() => pages.current?.goTo(page + 1, true)}><Icon name="right" /></button>
          <button className="btn icon-btn" type="button" aria-label="Close" ref={close} onClick={onClose}><Icon name="close" /></button>
        </div>
      </div>
      <div className="source-body" ref={setBody}>
        <ScrollRoot.Provider value={body}>
          {body && <PdfPages ref={pages} path={source.path} version={version} page={source.page}
            onPage={(n, t) => { setPage(n); setTotal(t); onPage(n); }} />}
        </ScrollRoot.Provider>
      </div>
    </aside>
  );
}
