import { useMemo } from "react";
import { lineDiff } from "../lib/diff.ts";

/** The lines that changed from one text to another. */
export function Diff({ from, to, label, same }: { from: string; to: string; label: string; same: string }) {
  const lines = useMemo(() => lineDiff(from, to), [from, to]);
  if (!lines) return <p className="muted">These two versions differ too much to compare here.</p>;
  if (lines.length === 0) return <p className="muted">{same}</p>;
  return (
    <pre className="diff" aria-label={label}>
      {lines.map((l, i) => <span key={i} className={l.kind === "same" ? undefined : l.kind}>{l.text}</span>)}
    </pre>
  );
}
