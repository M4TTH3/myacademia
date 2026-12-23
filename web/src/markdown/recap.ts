// A session's recap, cut at its points (### headings). A point that links to a question of the notes
// leads there as a whole. No DOM or React here, so it runs under node --test.

import type { Token } from "markdown-it";
import { target } from "./plugins.ts";
import { meta, type CallMeta, type Heading } from "./syntax.ts";

export interface Part {
  tokens: Token[];
  question?: Heading; // where the point leads
}

type Find = (path: string, fragment: string) => Heading | undefined;

/** find gives the question a link leads to. A link that ends its point goes, as the page draws its own. */
export function recapParts(tokens: Token[], find: Find): Part[] {
  const parts: Part[] = [];
  const cuts = tokens.flatMap((t, i) => (i === 0 || (t.type === "heading_open" && t.level === 0) ? [i] : []));
  cuts.forEach((from, n) => {
    const part = tokens.slice(from, cuts[n + 1]);
    const question = part[0].tag === "h3" ? takeLink(part, find) : undefined;
    const last = parts.at(-1);
    if (question || !last || last.question) parts.push({ tokens: part, question });
    else last.tokens.push(...part);
  });
  return parts;
}

/** The first question part links to. */
function takeLink(part: Token[], find: Find): Heading | undefined {
  for (const [i, t] of part.entries()) {
    const kids = t.type === "inline" ? t.children ?? [] : [];
    for (const [k, kid] of kids.entries()) {
      const call = kid.type === "call" ? meta<CallMeta>(kid).call : null;
      if (call?.name !== "link" || call.err) continue;
      const to = target(call.body);
      const question = find(to.path, to.fragment);
      if (!question) continue;
      if (part[i + 1]?.type === "paragraph_close" && i + 2 === part.length && k === kids.length - 1) {
        const rest = kids.slice(0, k);
        while (rest.length && (rest.at(-1)!.type.endsWith("break") || (rest.at(-1)!.type === "text" && !rest.at(-1)!.content.trim()))) rest.pop();
        if (rest.length) t.children = rest;
        else part.splice(i - 1, 3);
      }
      return question;
    }
  }
}
