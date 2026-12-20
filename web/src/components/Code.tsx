import { useMemo } from "react";
import { lazyModule, useModule } from "../lib/lazy.ts";

const hljs = lazyModule(() => import("../lib/highlight.ts"));

/** Code, plain until highlight.js has loaded. lang is a fence's info string or a file extension. */
export function Code({ code, lang, className, line }: { code: string; lang: string; className?: string; line?: number }) {
  const hl = useModule(hljs);
  const html = useMemo(() => hl?.highlight(code, lang) ?? null, [hl, code, lang]);
  if (html === null) return <pre className={className} data-line={line}><code key="plain">{code}</code></pre>;
  // Safe: highlight() returns escaped text in class-only spans.
  return <pre className={className} data-line={line}><code key="html" dangerouslySetInnerHTML={{ __html: html }} /></pre>;
}
