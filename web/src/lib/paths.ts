// Vault paths are "/"-separated, relative to the vault root, "" for the root.

import table from "../../../internal/vault/kinds.json" with { type: "json" };

type Kind = "markdown" | "text" | "html" | "svg" | "pdf" | "image" | "audio" | "video" | "other";

// The server decides by the same list (internal/vault/kind.go).
const kinds = new Map(Object.entries(table).flatMap(([kind, types]) =>
  Object.values(types).flat().map((e): [string, Kind] => [e, kind as Kind])));

export function ext(p: string): string {
  const name = baseName(p);
  const i = name.lastIndexOf(".");
  return i > 0 ? name.slice(i + 1).toLowerCase() : "";
}

export function kindOf(p: string): Kind {
  return kinds.get(ext(p)) ?? "other";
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

/** An HTML file run as a demo. */
export function demoUrl(p: string, theme: string): string {
  return "/api/demo/" + encodePath(p) + "?theme=" + theme;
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

/** The source line an "L120" fragment names, or 0. No heading's id has a capital. */
export const lineOf = (fragment: string): number => Number(/^L(\d{1,7})$/.exec(fragment)?.[1] ?? 0);

/** The page a "page=N" fragment names, or 1. */
export function pageOf(fragment: string): number {
  const m = /^page=(\d+)/.exec(fragment);
  return m ? Math.max(1, Number(m[1])) : 1;
}

/** Course folders sit directly in a term folder and are named like a course code: CS451, STAT 341. */
export const courseCode = /^[A-Za-z]{2,6}\s?\d{2,4}[A-Za-z]?$/;
