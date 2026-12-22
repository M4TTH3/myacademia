// Vault paths are "/"-separated, relative to the vault root, "" for the root.

type Kind = "markdown" | "text" | "html" | "svg" | "pdf" | "image" | "audio" | "video" | "other";

// Mirrors the server's extension allowlist in internal/vault/kind.go.
const kinds: Record<string, Kind> = {
  md: "markdown", markdown: "markdown",
  html: "html", htm: "html",
  svg: "svg",
  pdf: "pdf",
  png: "image", jpg: "image", jpeg: "image", gif: "image", webp: "image", avif: "image",
  mp3: "audio", m4a: "audio", wav: "audio", ogg: "audio",
  mp4: "video", webm: "video",
  csv: "text", json: "text",
};
for (const e of ["txt", "tsv", "yaml", "yml", "toml", "ini", "cfg", "log", "tex", "bib", "sty", "cls", "xml", "css",
  "py", "go", "js", "ts", "java", "c", "h", "cc", "cpp", "hpp", "rs", "sh", "sql", "r", "m", "jl", "hs", "ml",
  "scala", "kt", "swift", "canvas"]) {
  kinds[e] = "text";
}

export function ext(p: string): string {
  const name = baseName(p);
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(i + 1).toLowerCase() : "";
}

export function kindOf(p: string): Kind {
  return kinds[ext(p)] ?? "other";
}

export function baseName(p: string): string {
  return p.slice(p.lastIndexOf("/") + 1);
}

export function parentOf(p: string): string {
  const i = p.lastIndexOf("/");
  return i < 0 ? "" : p.slice(0, i);
}

export function joinPath(dir: string, name: string): string {
  return dir ? dir + "/" + name : name;
}

/** Notes without ".md", other files in full. */
export function displayName(p: string): string {
  const name = baseName(p);
  return kindOf(name) === "markdown" ? name.replace(/\.(md|markdown)$/i, "") : name;
}

export function stem(p: string): string {
  const name = baseName(p);
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(0, i) : name;
}

/** Each segment percent-encoded, as the API expects. */
export function encodePath(p: string): string {
  return p.split("/").map(encodeURIComponent).join("/");
}

/** decodeURIComponent that leaves a malformed escape as it is instead of throwing. */
export function decode(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

export function decodePath(p: string): string {
  return p.split("/").map(decode).join("/");
}

export function fileUrl(p: string, hash = ""): string {
  return "/files/" + encodePath(p) + (hash ? "#" + hash : "");
}

export function rawUrl(p: string): string {
  return "/api/raw/" + encodePath(p);
}

export function downloadUrl(p: string): string {
  return "/api/download/" + encodePath(p);
}

export function isHidden(p: string): boolean {
  return p.split("/").some((s) => s.startsWith("."));
}

/** Where an item in the trash came from: its path less .trash/ and the " (trash 2)" a taken name gets. */
export function trashHome(p: string): string {
  return p.replace(/^\.trash\//, "").replace(/ \(trash \d+\)(?=\.[^./]*$|\/|$)/g, "");
}

/** The id a heading gets in the page, for #fragment links. */
export function slugify(text: string): string {
  return text.trim().toLowerCase()
    .replace(/\s+/g, "-")
    .replace(/[^\p{L}\p{N}_-]/gu, "")
    .replace(/-+/g, "-") || "section";
}

/** The page a "page=N" fragment names, or 1. */
export function pageOf(fragment: string): number {
  const m = /^page=(\d+)/.exec(fragment);
  return m ? Math.max(1, Number(m[1])) : 1;
}

/** Course folders sit directly in a term folder and are named like a course code: CS451, STAT 341. */
export const courseCode = /^[A-Za-z]{2,6}\s?\d{2,4}[A-Za-z]?$/;
