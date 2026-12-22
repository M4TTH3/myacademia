// What changed between two texts, by line.

import { structuredPatch } from "diff";

export interface DiffLine {
  kind: "hunk" | "add" | "del" | "same";
  text: string;
}

/** The changed lines from a to b with three around them, or null when they differ too much to compare. */
export function lineDiff(a: string, b: string): DiffLine[] | null {
  const p = structuredPatch("", "", a, b, "", "", { context: 3, timeout: 2000 });
  if (!p) return null;
  return p.hunks.flatMap((h) => [
    { kind: "hunk" as const, text: `Line ${h.newStart}` },
    ...h.lines.map((l): DiffLine => ({
      kind: l[0] === "+" ? "add" : l[0] === "-" ? "del" : l[0] === "\\" ? "hunk" : "same",
      text: l[0] === "\\" ? "No line break at the end" : l,
    })),
  ]);
}
