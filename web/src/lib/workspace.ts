// Tabs and panes: one workspace for no session and one per learning session, saved on the server
// (docs/api.md). Each change is an op, applied here at once and kept until saved, so a save refused
// as stale is redone on the saved copy. Requests go one at a time, so answers never cross.
// No DOM or React here, so it runs under node --test.

export interface Spot {
  line?: number; // a note's source line
  page?: number; // a PDF's page
  frac?: number; // anything else: how far down, 0 to 1
}

export interface Place extends Spot {
  path: string;
}

export interface Workspace {
  tabs: Place[];
  main: Place | null; // null: the workspace's home page
  side: Place | null; // null: not split
}

export type Pane = "main" | "side";

export type Op =
  | { op: "pin"; place: Place }
  | { op: "unpin"; path: string }
  | { op: "show"; pane: Pane; place: Place | null }
  | { op: "spot"; pane: Pane; path: string; spot: Spot }
  | { op: "move"; from: string; to: string };

export const MAX_TABS = 40;

export const emptyWorkspace = (): Workspace => ({ tabs: [], main: null, side: null });

function spotOf(s: Spot): Spot {
  const out: Spot = {};
  if (s.line) out.line = s.line;
  if (s.page) out.page = s.page;
  if (s.frac) out.frac = s.frac;
  return out;
}

const placeOf = (path: string, s: Spot): Place => ({ path, ...spotOf(s) });

/** What the second pane shows once path is opened in the first: never the same file, but what it takes the place of. */
export function beside(ws: Workspace, path: string): Place | null {
  if (ws.side?.path !== path) return ws.side;
  return ws.main?.path === path ? null : ws.main;
}

/** The workspace after op. A pin past MAX_TABS changes nothing. */
export function apply(ws: Workspace, op: Op): Workspace {
  switch (op.op) {
    case "pin": {
      const at = ws.tabs.findIndex((t) => t.path === op.place.path);
      if (at >= 0) return ws;
      if (ws.tabs.length >= MAX_TABS) return ws;
      return { ...ws, tabs: [...ws.tabs, placeOf(op.place.path, op.place)] };
    }
    case "unpin":
      return { ...ws, tabs: ws.tabs.filter((t) => t.path !== op.path) };
    case "show":
      return { ...ws, [op.pane]: op.place && placeOf(op.place.path, op.place) };
    case "spot": {
      const pane = ws[op.pane];
      return {
        ...ws,
        tabs: ws.tabs.map((t) => (t.path === op.path ? placeOf(t.path, op.spot) : t)),
        [op.pane]: pane && pane.path === op.path ? placeOf(pane.path, op.spot) : pane,
      };
    }
    case "move":
      return follow(ws, op.from, op.to);
  }
}

export const applyAll = (ws: Workspace, ops: Op[]) => ops.reduce(apply, ws);

const within = (p: string, base: string) => p === base || p.startsWith(base + "/");

/** p after a move of from (a file or folder) to to. */
export function moved(p: string, from: string, to: string): string {
  return within(p, from) ? to + p.slice(from.length) : p;
}

/** The workspace after a move, as the server keeps it: a tab that would repeat another goes. The same object if nothing moved. */
export function follow(ws: Workspace, from: string, to: string): Workspace {
  const hit = (p: Place | null) => !!p && within(p.path, from);
  if (!ws.tabs.some(hit) && !hit(ws.main) && !hit(ws.side)) return ws;
  const seen = new Set<string>();
  const tabs: Place[] = [];
  for (const t of ws.tabs) {
    const path = moved(t.path, from, to);
    if (seen.has(path)) continue;
    seen.add(path);
    tabs.push(path === t.path ? t : { ...t, path });
  }
  const pane = (p: Place | null) => (hit(p) ? { ...p!, path: moved(p!.path, from, to) } : p);
  return { tabs, main: pane(ws.main), side: pane(ws.side) };
}

const num = (x: unknown, max: number) => (typeof x === "number" && Number.isFinite(x) && x > 0 && x <= max ? x : undefined);

function toPlace(x: unknown): Place | null {
  if (!x || typeof x !== "object") return null;
  const o = x as Record<string, unknown>;
  if (typeof o.path !== "string" || !o.path) return null;
  return placeOf(o.path, { line: num(o.line, 1e7), page: num(o.page, 1e6), frac: num(o.frac, 1) });
}

/** A workspace from the server, with anything malformed left out. */
export function normalize(x: unknown): Workspace {
  const o = (x && typeof x === "object" ? x : {}) as Record<string, unknown>;
  const seen = new Set<string>();
  const tabs: Place[] = [];
  for (const t of Array.isArray(o.tabs) ? o.tabs : []) {
    const p = toPlace(t);
    if (p && !seen.has(p.path) && tabs.length < MAX_TABS) {
      seen.add(p.path);
      tabs.push(p);
    }
  }
  return { tabs, main: toPlace(o.main), side: toPlace(o.side) };
}

export interface Snapshot {
  session: string;
  version: number;
  workspace: Workspace;
  left?: string; // an entered session that no longer exists
}

/** How the store reaches the server. put returns the new version. */
export interface Transport {
  get(): Promise<Snapshot>;
  put(session: string, base: number, ws: Workspace, keepalive: boolean): Promise<number>;
  enter(session: string): Promise<Snapshot>;
}

/** put's answer when the saved workspace moved on: it carries the saved one. */
export class Stale extends Error {
  readonly snapshot: Snapshot;
  constructor(snapshot: Snapshot) {
    super("stale");
    this.snapshot = snapshot;
  }
}

/** put's answer when the changes can never be saved: the session is gone, or the server refused them. */
export class Gone extends Error {}

export interface State {
  loaded: boolean;
  session: string;
  workspace: Workspace;
}

const SESSIONS = "Sessions/";

/** The workspace in use, saved a moment after each change. */
export class WorkspaceStore {
  state: State = { loaded: false, session: "", workspace: emptyWorkspace() };
  /** Called when the workspace in use becomes another session's, with where to go. */
  onSwitch: (s: Snapshot) => void = () => {};
  private version = 0;
  private pending: Op[] = [];
  /** How many of pending the put in flight carries. */
  private sending = 0;
  /** The request chain, and whether one is out. */
  private queue: Promise<unknown> = Promise.resolve();
  private busy = false;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private failures = 0;
  private readonly listeners = new Set<() => void>();
  private readonly t: Transport;
  private readonly delay: number;

  constructor(t: Transport, delay = 800) {
    this.t = t;
    this.delay = delay;
  }

  subscribe = (fn: () => void) => {
    this.listeners.add(fn);
    return () => void this.listeners.delete(fn);
  };

  get = () => this.state;

  private set(session: string, workspace: Workspace, loaded = true) {
    this.state = { loaded, session, workspace };
    for (const fn of this.listeners) fn();
  }

  /** Runs fn after every request before it, so versions and sessions never cross. */
  private serial<T>(fn: () => Promise<T>): Promise<T> {
    const run = this.queue.then(async () => {
      this.busy = true;
      try {
        return await fn();
      } finally {
        this.busy = false;
      }
    });
    this.queue = run.catch(() => {});
    return run;
  }

  /** A switch drops the old workspace's waiting changes. Moves stay: the copy that came may predate one. */
  private dropFor(session: string) {
    if (session !== this.state.session) this.pending = this.pending.filter((o) => o.op === "move");
  }

  /** Takes the server's copy, with the changes still waiting on top. */
  private adopt(s: Snapshot) {
    const was = this.state;
    if (was.loaded) this.dropFor(s.session);
    this.version = s.version;
    this.set(s.session, applyAll(normalize(s.workspace), this.pending));
    if (this.pending.length) this.schedule(this.delay);
    if (was.loaded && (s.session !== was.session || s.left)) this.onSwitch(s);
  }

  /** Loads the workspace in use, after saving what is waiting. Another device may have switched it. */
  refresh(): Promise<void> {
    return this.serial(async () => {
      await this.save(false).catch(() => {});
      this.adopt(await this.t.get());
    });
  }

  do(op: Op) {
    // Scrolling makes many spots: only the latest one per pane and file needs saving. One in flight stays.
    const last = this.pending.length > this.sending ? this.pending[this.pending.length - 1] : undefined;
    if (op.op === "spot" && last?.op === "spot" && last.pane === op.pane && last.path === op.path) this.pending.pop();
    this.pending.push(op);
    this.set(this.state.session, apply(this.state.workspace, op), this.state.loaded);
    this.schedule(this.delay);
  }

  private schedule(ms: number) {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.flush().catch(() => {}), ms);
  }

  /** Saves what is waiting. keepalive lets it finish as the page closes. */
  flush(keepalive = false): Promise<void> {
    return this.serial(() => this.save(keepalive));
  }

  /**
   * Saves what is waiting as the page goes away. Queued behind a request still out it would start
   * too late, so then it goes at once and its answer is ignored: if it lands, the next save redoes it.
   */
  flushOnClose() {
    if (!this.busy) return void this.flush(true).catch(() => {});
    if (this.state.loaded && this.pending.length) {
      void this.t.put(this.state.session, this.version, this.state.workspace, true).catch(() => {});
    }
  }

  private async save(keepalive: boolean) {
    clearTimeout(this.timer);
    if (!this.state.loaded) return;
    for (let tries = 0; tries < 3 && this.pending.length; tries++) {
      const n = (this.sending = this.pending.length);
      const { session, workspace } = this.state;
      try {
        this.version = await this.t.put(session, this.version, workspace, keepalive);
        this.pending = this.pending.slice(n);
        this.failures = 0;
      } catch (e) {
        if (e instanceof Stale) {
          // Redo the waiting changes on the saved copy, then try again. A copy under another name
          // is the session renamed before its event came.
          const copy = normalize(e.snapshot.workspace);
          const next = applyAll(copy, this.pending);
          this.version = e.snapshot.version;
          this.set(e.snapshot.session !== session ? e.snapshot.session : this.state.session, next);
          if (JSON.stringify(next) === JSON.stringify(copy)) this.pending = [];
          continue;
        }
        if (e instanceof Gone) {
          // A session renamed meanwhile is saved under its new name.
          if (this.state.session !== session) continue;
          this.pending = [];
          this.adopt(await this.t.get());
          return;
        }
        // Offline or a server error: keep the changes and try again later, less often each time.
        this.failures++;
        this.schedule(Math.min(60_000, 2_000 * 2 ** this.failures));
        throw e;
      } finally {
        this.sending = 0;
      }
    }
    // A change made while the save was out may have set a timer for what is now saved.
    if (this.pending.length) this.schedule(this.delay);
    else clearTimeout(this.timer);
  }

  /** Enters a session's workspace, "" for the default one, and reports where to go. */
  enter(session: string): Promise<Snapshot> {
    return this.serial(async () => {
      await this.save(false).catch(() => {});
      const s = await this.t.enter(session);
      this.dropFor(s.session);
      this.version = s.version;
      this.set(s.session, applyAll(normalize(s.workspace), this.pending));
      if (this.pending.length) this.schedule(this.delay);
      return s;
    });
  }

  /**
   * Follows a move in the vault. The server rewrote its copy already, but changes not saved yet, a
   * copy on its way here, or a save that landed after the move need it redone: it waits as an op.
   */
  follow(from: string, to: string) {
    let session = this.state.session;
    if (session && from === SESSIONS + session && to.startsWith(SESSIONS) && !to.slice(SESSIONS.length).includes("/")) {
      session = to.slice(SESSIONS.length);
    }
    const next = follow(this.state.workspace, from, to);
    // A save that landed just after the move may have put the old paths back, so a change here is saved too.
    if (this.pending.length || this.busy || next !== this.state.workspace) {
      this.pending.push({ op: "move", from, to });
      this.schedule(this.delay);
    }
    this.set(session, next, this.state.loaded);
  }
}
