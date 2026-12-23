// The API in docs/api.md. The CSRF token lives only in this module's memory, never in storage, URLs or logs.

import { encodePath } from "./paths.ts";
import type { Workspace } from "./workspace.ts";

export interface Entry {
  path: string;
  name: string;
  type: "file" | "folder";
  size: number;
  modified: string;
}

export interface FileData extends Entry {
  hash: string;
  kind: string;
  contentType: string;
  text?: string;
  lease?: { holder: string; expiresAt: string };
}

export interface FolderData extends Entry {
  entries: Entry[];
}

export interface Written extends Entry {
  hash: string;
  created: boolean;
}

export interface Version {
  id: string;
  time: string;
  path: string; // where the file was in it
  title: string; // the person's words, "" for an automatic save
  changes: { actor: string; did: string }[];
}

/** Where the history is pushed. url is empty when it is not. */
export interface RepoState {
  url: string;
  commit?: string;
  pushedAt?: string;
  problem?: string;
}

export interface Key {
  id: number;
  name: string;
  readOnly: boolean;
  createdAt: string;
  lastUsedAt: string | null;
}

export interface Skill {
  name: string;
  description: string;
  path: string;
  /** Why Claude does not load it, when it does not. */
  problem?: string;
  /** Built in: it can be edited or reset, never deleted or saved empty. */
  builtIn?: boolean;
}

export interface SearchResult {
  path: string;
  title: string;
  snippet?: string;
  /** Where in the file it matched: a line of text, or a page of a PDF. */
  line?: number;
  page?: number;
}

export interface Backlink {
  path: string;
  title: string;
}

export interface CourseLink {
  text: string;
  target: string;
  vault?: boolean;
}

export interface Course {
  code: string;
  name: string;
  line: number;
  links: CourseLink[];
  weights: { item: string; weight: string }[];
  /** The course block's markdown less its info and deadlines. */
  notes: string;
}

export interface ScheduleFile {
  path: string;
  term: string;
  title: string;
  hash: string;
  courses: Course[];
}

export interface ScheduleItem {
  id: string;
  path: string;
  term: string;
  line: number;
  course: string;
  title: string;
  due: string;
  time: string;
  start: string;
  done: boolean;
  doneDate: string;
  weight: string;
  weightRow: string;
}

export interface Schedule {
  schedules: ScheduleFile[];
  items: ScheduleItem[];
}

export interface Session {
  /** The folder name under Sessions/. */
  id: string;
  title: string;
  course: string;
  /** The parent session's id, or "". */
  parent: string;
  status: "open" | "closed";
  started: string;
  lastActive: string;
  /** Entries kept in the recap. */
  points: number;
  fileCount: number;
  folder: string;
  recap: string;
  /** Its questions in full, or "" when it has none. */
  notes: string;
  /** Why session.yaml could not be read, when it could not. */
  problem?: string;
}

export interface SessionFile {
  path: string;
  /** A pseudo path such as Decks/Graphs deck, or "". */
  alias: string;
  touch: "read" | "moved" | "edited" | "created";
  at: string;
  exists: boolean;
}

export interface SessionDetail extends Session {
  hash: string;
  files: SessionFile[];
}

/** A place this window shows, as it tells the server. name is a page of the app that is no file. */
export interface Viewed {
  path?: string;
  page?: number;
  line?: number;
  to?: number; // the last line in view
  name?: string;
  question?: number; // of a part the reader picked
  box?: number;      // 0 for the question's title
}

export interface Viewing {
  window: string;
  visible: boolean;
  main: Viewed | null;
  side: Viewed | null;
  panel: Viewed | null;
  selected: Viewed | null;
}

export class ApiError extends Error {
  status: number;
  code: string;
  body: Record<string, unknown>;
  constructor(status: number, body: Record<string, unknown>) {
    super(typeof body.error === "string" ? body.error : `request failed (${status})`);
    this.status = status;
    this.code = typeof body.code === "string" ? body.code : "";
    this.body = body;
  }
}

let csrf = "";
let onSignedOut = () => {};

export function setCsrf(token: string) {
  csrf = token;
}

export function onUnauthorized(fn: () => void) {
  onSignedOut = fn;
}

function failed(status: number, body: Record<string, unknown>, url: string): ApiError {
  if (status === 401 && url !== "/api/auth/signin") onSignedOut();
  return new ApiError(status, body);
}

async function send(method: string, url: string, body?: unknown, keepalive = false): Promise<Response> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && csrf) headers["X-CSRF-Token"] = csrf;
  const res = await fetch(url, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
    keepalive,
  });
  if (!res.ok) throw failed(res.status, await res.json().catch(() => ({})), url);
  return res;
}

async function request<T>(method: string, url: string, body?: unknown, keepalive = false): Promise<T> {
  const res = await send(method, url, body, keepalive);
  return res.status === 204 ? (undefined as T) : res.json().catch(() => ({}));
}

const file = (route: string, p: string) => `/api/${route}/${encodePath(p)}`;

export function versionUrl(id: string, p: string, download = false): string {
  return `/api/versions/${id}/${encodePath(p)}${download ? "?download=1" : ""}`;
}

export const api = {
  me: () => request<{ username: string; via: string; csrfToken?: string }>("GET", "/api/auth/me"),
  signIn: (username: string, password: string) =>
    request<{ username: string; csrfToken: string }>("POST", "/api/auth/signin", { username, password }),
  signOut: () => request<void>("POST", "/api/auth/signout"),

  keys: () => request<{ keys: Key[] }>("GET", "/api/keys"),
  createKey: (name: string, readOnly: boolean) => request<{ key: Key; token: string }>("POST", "/api/keys", { name, readOnly }),
  revokeKey: (id: number) => request<void>("DELETE", `/api/keys/${id}`),

  tree: () => request<{ entries: Entry[] }>("GET", "/api/tree"),
  get: (p: string) => request<FileData | FolderData>("GET", file("files", p)),
  /** The hash a change to the file as it is now must be based on. */
  hashOf: async (p: string) => ((await api.get(p)) as FileData).hash,
  write: (p: string, content: string, baseHash?: string) =>
    request<Written>("PUT", file("files", p), baseHash ? { content, baseHash } : { content }),
  remove: (p: string, baseHash?: string) =>
    request<{ path: string; trashPath: string }>("DELETE", file("files", p) + (baseHash ? "?baseHash=" + baseHash : "")),
  mkdir: (p: string) => request<Entry>("POST", file("folders", p)),
  move: (from: string, to: string, baseHash?: string) =>
    request<Entry>("POST", "/api/move", baseHash ? { from, to, baseHash } : { from, to }),

  lease: (p: string) => request<{ holder: string; expiresAt: string; ttlSeconds: number }>("PUT", file("leases", p)),
  release: (p: string, keepalive = false) => request<void>("DELETE", file("leases", p), undefined, keepalive),

  search: (q: string, kind: "text" | "name", limit: number) =>
    request<{ results: SearchResult[] }>("GET", `/api/search?q=${encodeURIComponent(q)}&kind=${kind}&limit=${limit}`),
  links: (p: string) => request<{ backlinks: Backlink[] }>("GET", file("links", p)),

  history: (p: string) => request<{ versions: Version[] }>("GET", file("history", p)),
  versionText: (id: string, p: string) => send("GET", versionUrl(id, p)).then((r) => r.text()),
  restore: (p: string, version: string, baseHash?: string) =>
    request<{ file: Written; restoredFrom: string }>("POST", file("restore", p), baseHash ? { version, baseHash } : { version }),
  skills: () => request<{ skills: Skill[] }>("GET", "/api/skills"),
  resetSkill: (name: string) => request<Written>("POST", `/api/skills/${encodeURIComponent(name)}/reset`),
  sessions: (touching?: string) =>
    request<{ sessions: Session[]; current: string }>("GET", "/api/sessions" + (touching ? "?file=" + encodeURIComponent(touching) : "")),
  session: (id: string) => request<SessionDetail>("GET", `/api/sessions/${encodeURIComponent(id)}`),
  setAliases: (id: string, aliases: { path: string; alias: string }[]) =>
    request<SessionDetail>("POST", `/api/sessions/${encodeURIComponent(id)}/aliases`, { aliases }),
  /** The workspace in use, or a session's without entering it. */
  workspace: (session = "") =>
    request<Record<string, unknown>>("GET", "/api/workspace" + (session ? "?session=" + encodeURIComponent(session) : "")),
  saveWorkspace: (session: string, baseVersion: number, workspace: Workspace, keepalive: boolean) =>
    request<{ version: number }>("PUT", "/api/workspace", { session, baseVersion, workspace }, keepalive),
  /** Switches to a session's workspace and records the web app's edits in it, or stops when it is "". */
  enterWorkspace: (session: string) => request<Record<string, unknown>>("POST", "/api/workspace/enter", { session }),
  claimShow: (id: string, offered: boolean) =>
    request<{ path: string; page?: number; line?: number; label?: string }>("POST", `/api/show/${encodeURIComponent(id)}/claim`, { offered }),
  viewing: (v: Viewing, keepalive: boolean) => request<void>("PUT", "/api/viewing", v, keepalive),
  schedule: () => request<Schedule>("GET", "/api/schedule"),
  tickItem: (id: string, done: boolean, baseHash: string) =>
    request<{ item: ScheduleItem; file: Written }>("POST", `/api/schedule/items/${id}`, { done, baseHash }),
  checkpoint: (message: string) => request<{ committed: boolean; id: string }>("POST", "/api/checkpoint", { message }),
  repo: () => request<RepoState>("GET", "/api/repo"),
};

/** Uploads files into a folder. XMLHttpRequest, because fetch cannot report upload progress. */
export function upload(folder: string, files: File[], onProgress: (fraction: number) => void,
  baseHashes?: Record<string, string>): Promise<{ files: Written[] }> {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    for (const f of files) form.append("file", f, f.name);
    if (baseHashes) form.append("baseHashes", JSON.stringify(baseHashes));
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/upload/" + encodePath(folder));
    xhr.setRequestHeader("X-CSRF-Token", csrf);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded / e.total);
    };
    xhr.onload = () => {
      let data: Record<string, unknown> = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        // not JSON
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data as unknown as { files: Written[] });
      else reject(failed(xhr.status, data, ""));
    };
    xhr.onerror = () => reject(new ApiError(0, { error: "the upload could not reach the server" }));
    xhr.send(form);
  });
}

/** "You" for the web app, a key's name for an agent. */
export function actorName(actor: string): string {
  if (actor === "web") return "You";
  if (actor.startsWith("key:")) return actor.slice(4);
  return actor;
}

export const diskFull = (e: unknown) => e instanceof ApiError && e.code === "disk_full";

/** A refusal in words, for a notice or a toast. */
export function why(e: unknown): string {
  if (!(e instanceof ApiError)) return "The server could not be reached.";
  switch (e.code) {
    case "disk_full": return "The server's disk is full, so the change was not saved. Free some space on the server, then try again.";
    case "exists": return "Something with that name is already there.";
    case "key_name_taken": return "Another key has that name. Sessions and history go by a key's name, so choose a different one.";
    case "busy": return `${actorName(String(e.body.holder ?? ""))} is editing it. Try again in a minute.`;
    case "conflict": return "It changed since you opened it. Reload and try again.";
    case "not_found": return "It is no longer there.";
    case "bad_path": return "That name cannot be used. Leave out a leading dot and the characters \\ : * ? \" < > |.";
    case "forbidden": return "That cannot be done to the top folder.";
    case "protected": return "This skill is built in. It can be edited or reset, but not deleted, moved or saved empty.";
    case "not_folder": return "A folder on the way is a file.";
    default: return e.message.charAt(0).toUpperCase() + e.message.slice(1) + ".";
  }
}
