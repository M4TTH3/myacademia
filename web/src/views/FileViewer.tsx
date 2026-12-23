// Files that are not notes. SVG shows as an image so its scripts never run. HTML goes in a sandboxed
// iframe, and /api/raw/ serves it with a sandbox CSP too.

import { useContext, useEffect, useRef, useState } from "react";
import { PaneContext } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { Code } from "../components/Code.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { FileMenu } from "../components/Menu.tsx";
import { PinButton } from "../components/Tabs.tsx";
import { PdfPages, type PdfPagesHandle } from "../components/Pdf.tsx";
import type { FileData } from "../lib/api.ts";
import { downloadUrl, ext, kindOf, pageOf, rawUrl } from "../lib/paths.ts";
import { sessionUrl, useTouching } from "../lib/sessions.ts";
import { byFraction, readFrom, recordSpot, savedSpot, setPage, usePlace, useWs } from "../lib/tabs.ts";

function size(n: number): string {
  if (n < 1024) return `${n} bytes`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function FileViewer({ file, hash }: { file: FileData; hash: string }) {
  const path = file.path;
  const kind = kindOf(path);
  const [at, setAt] = useState<{ n: number; total: number } | null>(null);
  const sessions = useTouching(path);
  const pane = useContext(PaneContext);

  // A PDF opens at the page the address names, else where it was left: known once the workspace loads.
  const loaded = useWs((s) => s.loaded);
  const firstPage = () => (hash ? pageOf(hash) : savedSpot(pane, path)?.page ?? 1);
  const [start, setStart] = useState(() => (hash || loaded ? firstPage() : 0));
  useEffect(() => {
    if (hash || (!start && loaded)) setStart(firstPage());
  }, [loaded, hash]);
  // The way back from what Claude showed is exact, which the saved page is not.
  const [off] = useState(() => (hash ? undefined : savedSpot(pane, path)?.off));
  const pages = useRef<PdfPagesHandle>(null);
  useEffect(() => {
    if (kind === "pdf") return readFrom(pane, path, () => pages.current?.top() ?? { page: start || 1 });
  }, [kind, pane, path, start]);
  usePlace(path, kind === "pdf" ? null : byFraction, !!hash);
  // The hash in the address makes the browser fetch a changed file again.
  const src = `${rawUrl(path)}?v=${file.hash.slice(0, 16)}`;

  let body;
  switch (kind) {
    case "pdf":
      body = <PdfPages ref={pages} path={path} key={file.hash} page={start || 1} off={off} onPage={(n, total) => {
        setAt({ n, total });
        setPage(pane, path, n);
        recordSpot(pane, path, n > 1 ? { page: n } : {});
      }} />;
      break;
    case "image":
    case "svg":
      body = <div className={kind === "svg" ? "viewer is-svg" : "viewer"}><img src={src} alt={file.name} /></div>;
      break;
    case "html":
      body = <iframe className="viewer-frame" src={src} sandbox="" title={file.name} />;
      break;
    default:
      body = typeof file.text === "string"
        ? <Code className="text-view" code={file.text} lang={ext(path)} />
        : (
          <div className="file-card">
            <Icon name={kindIcon(kind)} />
            <h1>{file.name}</h1>
            <p>{size(file.size)}. This kind of file cannot be shown here.</p>
            <a className="btn btn-primary" href={downloadUrl(path)} download><Icon name="download" />Download</a>
          </div>
        );
  }

  return (
    <>
      <Bar path={path}>
        {kind === "pdf" && at && <span className="bar-status num hide-sm">Page {at.n} of {at.total}</span>}
        {kind === "html" && (
          <a className="btn icon-btn" href={rawUrl(path)} target="_blank" rel="noopener" aria-label="Open on its own" title="Open on its own">
            <Icon name="external" />
          </a>
        )}
        <PinButton path={path} />
        <a className="btn icon-btn" href={downloadUrl(path)} download aria-label="Download" title="Download"><Icon name="download" /></a>
        <FileMenu path={path} />
      </Bar>
      <div className="page">
        {sessions.length > 0 && (
          <p className="used-in">
            Used in {sessions.map((x, i) => (
              <span key={x.id}>{i > 0 && ", "}<a href={sessionUrl(x.id)}>{x.title}</a></span>
            ))}
          </p>
        )}
        {body}
      </div>
    </>
  );
}
