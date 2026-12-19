// Files that are not notes. SVG shows as an image so its scripts never run. HTML goes in a sandboxed
// iframe, and /api/raw/ serves it with a sandbox CSP too.

import { useState } from "react";
import { Bar } from "../components/Bar.tsx";
import { Code } from "../components/Code.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { FileMenu } from "../components/Menu.tsx";
import { PdfPages } from "../components/Pdf.tsx";
import type { FileData } from "../lib/api.ts";
import { downloadUrl, ext, kindOf, pageOf, rawUrl } from "../lib/paths.ts";
import { sessionUrl, useTouching } from "../lib/sessions.ts";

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
  // The hash in the address makes the browser fetch a changed file again.
  const src = `${rawUrl(path)}?v=${file.hash.slice(0, 16)}`;

  let body;
  switch (kind) {
    case "pdf":
      body = <PdfPages path={path} key={file.hash} page={pageOf(hash)} onPage={(n, total) => setAt({ n, total })} />;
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
