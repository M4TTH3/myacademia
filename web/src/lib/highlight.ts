// highlight.js with the languages a student is likely to paste. Loaded on first use by Code.tsx.

import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import c from "highlight.js/lib/languages/c";
import cpp from "highlight.js/lib/languages/cpp";
import css from "highlight.js/lib/languages/css";
import diff from "highlight.js/lib/languages/diff";
import go from "highlight.js/lib/languages/go";
import haskell from "highlight.js/lib/languages/haskell";
import java from "highlight.js/lib/languages/java";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import kotlin from "highlight.js/lib/languages/kotlin";
import latex from "highlight.js/lib/languages/latex";
import markdown from "highlight.js/lib/languages/markdown";
import matlab from "highlight.js/lib/languages/matlab";
import ocaml from "highlight.js/lib/languages/ocaml";
import python from "highlight.js/lib/languages/python";
import r from "highlight.js/lib/languages/r";
import rust from "highlight.js/lib/languages/rust";
import scala from "highlight.js/lib/languages/scala";
import sql from "highlight.js/lib/languages/sql";
import swift from "highlight.js/lib/languages/swift";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";

const langs = { bash, c, cpp, css, diff, go, haskell, java, javascript, json, kotlin, latex, markdown, matlab, ocaml, python, r, rust, scala, sql, swift, typescript, xml, yaml };
for (const [name, def] of Object.entries(langs)) hljs.registerLanguage(name, def);
// Extensions the languages do not already alias. .h is read as C++.
hljs.registerAliases(["shell"], { languageName: "bash" });
hljs.registerAliases(["h"], { languageName: "cpp" });
hljs.registerAliases(["m"], { languageName: "matlab" });

/** HTML for code, or null when lang (a fence's info string or a file extension) is not bundled. */
export function highlight(code: string, lang: string): string | null {
  const name = lang.trim().split(/\s+/)[0].toLowerCase();
  if (!name || !hljs.getLanguage(name)) return null;
  // Escaped text in class-only spans: no attributes, no styles, nothing that runs.
  return hljs.highlight(code, { language: name, ignoreIllegals: true }).value;
}
