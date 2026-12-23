import assert from "node:assert/strict";
import { mock, test } from "node:test";
import {
  apply, applyAll, beside, emptyWorkspace, follow, Gone, MAX_TABS, normalize, Stale,
  WorkspaceStore, type Op, type Snapshot, type Transport, type Workspace,
} from "./workspace.ts";

const ws = (tabs: string[], main: string | null = null, side: string | null = null): Workspace => ({
  tabs: tabs.map((path) => ({ path })),
  main: main === null ? null : { path: main },
  side: side === null ? null : { path: side },
});
const paths = (w: Workspace) => w.tabs.map((t) => t.path);

test("pin, unpin and show", () => {
  let w = apply(emptyWorkspace(), { op: "pin", place: { path: "a.md", line: 12 } });
  w = apply(w, { op: "pin", place: { path: "b.pdf", page: 3 } });
  assert.deepEqual(w.tabs, [{ path: "a.md", line: 12 }, { path: "b.pdf", page: 3 }]);
  // Pinning a tabbed file again keeps its place.
  assert.equal(apply(w, { op: "pin", place: { path: "a.md", line: 99 } }), w);
  w = apply(w, { op: "unpin", path: "a.md" });
  assert.deepEqual(paths(w), ["b.pdf"]);
  assert.equal(apply(w, { op: "unpin", path: "nope.md" }).tabs.length, 1);
  w = apply(w, { op: "show", pane: "side", place: { path: "c.md", line: 4 } });
  assert.deepEqual(w.side, { path: "c.md", line: 4 });
  assert.equal(apply(w, { op: "show", pane: "side", place: null }).side, null);
});

test("pins stop at the limit", () => {
  let w = emptyWorkspace();
  for (let i = 0; i < MAX_TABS + 5; i++) w = apply(w, { op: "pin", place: { path: `${i}.md` } });
  assert.equal(w.tabs.length, MAX_TABS);
});

test("a spot updates the pane and the file's tab, and only those", () => {
  let w = ws(["a.md", "b.md"], "a.md", "b.md");
  w = apply(w, { op: "spot", pane: "main", path: "a.md", spot: { line: 40 } });
  assert.deepEqual(w.main, { path: "a.md", line: 40 });
  assert.deepEqual(w.tabs[0], { path: "a.md", line: 40 });
  assert.deepEqual(w.tabs[1], { path: "b.md" });
  assert.deepEqual(w.side, { path: "b.md" });
  // A spot for a file the pane no longer shows still updates its tab.
  w = apply(w, { op: "spot", pane: "side", path: "a.md", spot: { line: 50 } });
  assert.deepEqual(w.side, { path: "b.md" });
  assert.equal(w.tabs[0].line, 50);
  // A new spot replaces the old one, and zeros are left out.
  w = apply(w, { op: "spot", pane: "main", path: "a.md", spot: { frac: 0.5, line: 0 } });
  assert.deepEqual(w.main, { path: "a.md", frac: 0.5 });
});

test("moves follow files and folders, as the server does", () => {
  const w = ws(["Fall 2026/CS451/a.md", "Fall 2026/CS4510/b.md", "c.md"], "Fall 2026/CS451/a.md", "Fall 2026/CS451/d.pdf");
  w.tabs[0].line = 7;
  const f = follow(w, "Fall 2026/CS451", "Done/CS451");
  assert.deepEqual(paths(f), ["Done/CS451/a.md", "Fall 2026/CS4510/b.md", "c.md"]);
  assert.equal(f.tabs[0].line, 7);
  assert.equal(f.main?.path, "Done/CS451/a.md");
  assert.equal(f.side?.path, "Done/CS451/d.pdf");
  assert.equal(follow(w, "Elsewhere", "Gone"), w, "an unrelated move changes nothing");
  // Onto a path a gone tab still holds: one tab is left.
  assert.deepEqual(paths(follow(ws(["c.md", "b.md"]), "b.md", "c.md")), ["c.md"]);
  // As an op, a move rewrites the ops before it.
  const ops: Op[] = [
    { op: "pin", place: { path: "Fall 2026/CS451/x.md" } },
    { op: "show", pane: "side", place: { path: "Fall 2026/CS451/a.md", line: 3 } },
    { op: "move", from: "Fall 2026/CS451", to: "Done/CS451" },
  ];
  const after = applyAll(emptyWorkspace(), ops);
  assert.deepEqual(paths(after), ["Done/CS451/x.md"]);
  assert.deepEqual(after.side, { path: "Done/CS451/a.md", line: 3 });
});

test("normalize keeps only well-formed places", () => {
  const w = normalize({
    tabs: [{ path: "a.md", line: 3 }, { path: "a.md" }, { path: "" }, null, 7, { path: "b.pdf", page: -2, frac: 4, line: "x" }],
    main: { path: "a.md", line: 1e9 },
    side: "nope",
  });
  assert.deepEqual(w, { tabs: [{ path: "a.md", line: 3 }, { path: "b.pdf" }], main: { path: "a.md" }, side: null });
  assert.deepEqual(normalize(null), emptyWorkspace());
  assert.deepEqual(normalize({ tabs: "x" }), emptyWorkspace());
});

const tick = () => new Promise((r) => setTimeout(r, 0));

/**
 * A fake server with the real one's rules (internal/server/handlers_workspace.go): versions, stale
 * saves, sessions that can vanish or be renamed, a save to a renamed session going to its new name,
 * and every vault move rewriting every row. Each request takes a few turns of the event loop, so
 * other work can run while it is out, and it fails if two are ever out at once.
 */
class FakeServer implements Transport {
  current = "";
  recording = "";
  rows = new Map<string, { ws: Workspace; version: number }>();
  sessions = new Set<string>();
  renamed = new Map<string, string>();
  puts = 0;
  offline = false;
  inFlight = 0;
  /** Lets a test send a request while another is out, as the page does when it closes. */
  concurrent = false;
  /** Runs while a request is out, before the server answers it. */
  before: (() => void) | null = null;
  /** Runs while a request is out, after the server has answered it but before the answer arrives. */
  meanwhile: (() => void) | null = null;

  row(s: string) {
    return this.rows.get(s) ?? { ws: emptyWorkspace(), version: 0 };
  }
  /** A vault move on the server: it rewrites every row it changes. The app hears of it later. */
  moveOnServer(from: string, to: string) {
    for (const [s, r] of this.rows) {
      const f = follow(r.ws, from, to);
      if (f !== r.ws) this.rows.set(s, { ws: f, version: r.version + 1 });
    }
    if (from.startsWith("Sessions/") && to.startsWith("Sessions/") && !to.slice(9).includes("/")) {
      const [a, b] = [from.slice(9), to.slice(9)];
      if (this.sessions.delete(a)) this.sessions.add(b);
      const r = this.rows.get(a);
      if (r) {
        this.rows.delete(a);
        this.rows.set(b, { ...r, version: r.version + 1 });
        for (const [k, v] of this.renamed) if (v === b || k === b) this.renamed.delete(k);
        for (const [k, v] of this.renamed) if (v === a) this.renamed.set(k, b);
        this.renamed.set(a, b);
      }
      if (this.current === a) this.current = b;
      if (this.recording === a) this.recording = b;
    }
  }
  /** A vault move, and the app hearing of it at once. */
  move(from: string, to: string, store?: WorkspaceStore) {
    this.moveOnServer(from, to);
    store?.follow(from, to);
  }
  private async out<T>(answer: () => T): Promise<T> {
    if (!this.concurrent) assert.equal(this.inFlight, 0, "two requests out at once");
    this.inFlight++;
    try {
      await tick();
      if (this.offline) throw new Error("offline");
      const first = this.before;
      this.before = null;
      first?.();
      const a = answer();
      const hook = this.meanwhile;
      this.meanwhile = null;
      hook?.();
      await tick();
      return a;
    } finally {
      this.inFlight--;
    }
  }
  private snap(left?: string): Snapshot {
    const r = this.row(this.current);
    return { session: this.current, version: r.version, workspace: structuredClone(r.ws), ...(left ? { left } : {}) };
  }
  get(): Promise<Snapshot> {
    return this.out(() => {
      let left: string | undefined;
      if (this.current && !this.sessions.has(this.current)) [left, this.current] = [this.current, ""];
      return this.snap(left);
    });
  }
  put(session: string, base: number, w: Workspace): Promise<number> {
    this.puts++;
    return this.out(() => {
      if (session && !this.sessions.has(session)) {
        const to = this.renamed.get(session);
        if (!to || !this.sessions.has(to)) throw new Gone();
        session = to;
      }
      const r = this.row(session);
      if (r.version !== base) throw new Stale({ session, version: r.version, workspace: structuredClone(r.ws) });
      this.rows.set(session, { ws: structuredClone(w), version: base + 1 });
      return base + 1;
    });
  }
  enter(session: string): Promise<Snapshot> {
    return this.out(() => {
      if (session && !this.sessions.has(session)) throw new Gone();
      const prev = this.current;
      this.current = session;
      if (!this.rows.has(session)) this.rows.set(session, { ws: emptyWorkspace(), version: 0 });
      if (session) this.recording = session;
      else if (prev && this.recording === prev) this.recording = "";
      return this.snap();
    });
  }
}

async function loaded(server = new FakeServer()) {
  const store = new WorkspaceStore(server, 10_000);
  await store.refresh();
  return { server, store };
}

test("changes are saved together, and scrolling saves only the latest spot", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "a.md" } });
  store.do({ op: "show", pane: "main", place: { path: "a.md" } });
  for (let line = 1; line <= 50; line++) store.do({ op: "spot", pane: "main", path: "a.md", spot: { line } });
  await store.flush();
  assert.equal(server.puts, 1);
  assert.deepEqual(server.row("").ws.tabs, [{ path: "a.md", line: 50 }]);
  await store.flush();
  assert.equal(server.puts, 1, "nothing left to save");
});

test("a stale save is redone on the saved copy", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "a.md" } });
  await store.flush();
  // Another device pins b.md meanwhile.
  server.rows.set("", { ws: ws(["a.md", "b.md"]), version: 2 });
  store.do({ op: "pin", place: { path: "c.md" } });
  store.do({ op: "unpin", path: "a.md" });
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["b.md", "c.md"]);
  assert.deepEqual(paths(store.state.workspace), ["b.md", "c.md"]);
  assert.equal(server.row("").version, 3);
});

test("a deleted file keeps its tab through saves", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "gone.md", line: 4 } });
  await store.flush();
  // Nothing on the server removes it: the app shows it as gone until it is closed or restored.
  store.do({ op: "spot", pane: "main", path: "gone.md", spot: { line: 5 } });
  await store.flush();
  assert.deepEqual(server.row("").ws.tabs, [{ path: "gone.md", line: 5 }]);
});

test("offline: changes wait and are saved later", async () => {
  const { server, store } = await loaded();
  server.offline = true;
  store.do({ op: "pin", place: { path: "a.md" } });
  await assert.rejects(store.flush());
  assert.deepEqual(paths(store.state.workspace), ["a.md"]);
  server.offline = false;
  store.do({ op: "pin", place: { path: "b.md" } });
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["a.md", "b.md"]);
});

test("changes save themselves, and one made offline is tried again until it lands", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const pass = async (ms: number) => {
      for (let t = 0; t < ms; t += 50) {
        mock.timers.tick(50);
        await new Promise((r) => setImmediate(r));
      }
    };
    const server = new FakeServer();
    const store = new WorkspaceStore(server, 800);
    void store.refresh();
    await pass(200);
    store.do({ op: "pin", place: { path: "a.md" } });
    await pass(500);
    assert.equal(server.puts, 0, "saved before the changes settled");
    await pass(600);
    assert.deepEqual(paths(server.row("").ws), ["a.md"]);

    server.offline = true;
    store.do({ op: "pin", place: { path: "b.md" } });
    await pass(20_000);
    const tries = server.puts;
    assert.ok(tries >= 3 && tries <= 6, `${tries} saves tried`);
    server.offline = false;
    await pass(60_000);
    assert.deepEqual(paths(server.row("").ws), ["a.md", "b.md"]);
  } finally {
    mock.timers.reset();
  }
});

test("a refused save is dropped for the saved copy, not retried forever", async () => {
  const { server, store } = await loaded();
  server.rows.set("", { ws: ws(["kept.md"]), version: 1 });
  const put = server.put.bind(server);
  server.put = async () => {
    throw new Gone(); // the app maps a 400 to this
  };
  store.do({ op: "pin", place: { path: "bad" } });
  await store.flush();
  server.put = put;
  assert.deepEqual(paths(store.state.workspace), ["kept.md"]);
});

test("entering and leaving sessions swaps workspaces and saves first", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  store.do({ op: "pin", place: { path: "mine.md" } });
  const s = await store.enter("Graphs");
  assert.equal(s.session, "Graphs");
  assert.deepEqual(paths(server.row("").ws), ["mine.md"], "saved before entering");
  assert.deepEqual(store.state.workspace, emptyWorkspace());
  store.do({ op: "pin", place: { path: "Sessions/Graphs/Recap.md" } });
  await store.enter("");
  assert.deepEqual(paths(server.row("Graphs").ws), ["Sessions/Graphs/Recap.md"]);
  assert.deepEqual(paths(store.state.workspace), ["mine.md"]);
});

test("a session deleted while in it: saving finds it gone and the app goes back to the default", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  server.rows.set("", { ws: ws(["mine.md"]), version: 1 });
  await store.enter("Graphs");
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  server.sessions.delete("Graphs");
  store.do({ op: "pin", place: { path: "x.md" } });
  await store.flush();
  assert.equal(store.state.session, "");
  assert.deepEqual(paths(store.state.workspace), ["mine.md"]);
  assert.equal(switched.length, 1);
  assert.equal(switched[0].left, "Graphs");
});

test("refresh picks up a switch made on another device", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  server.rows.set("Graphs", { ws: ws(["g.md"], "g.md"), version: 4 });
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  await store.refresh();
  assert.equal(switched.length, 0, "no switch when nothing changed");
  server.current = "Graphs";
  await store.refresh();
  assert.equal(store.state.session, "Graphs");
  assert.equal(switched.length, 1);
  assert.equal(switched[0].workspace.main?.path, "g.md");
});

test("changes made before the first load wait for it and land on the saved copy", async () => {
  const server = new FakeServer();
  server.sessions.add("Graphs");
  server.current = "Graphs";
  server.rows.set("Graphs", { ws: ws(["g.md"]), version: 2 });
  const store = new WorkspaceStore(server, 10_000);
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  store.do({ op: "pin", place: { path: "early.md" } });
  assert.equal(store.state.loaded, false);
  await store.flush();
  assert.equal(server.puts, 0, "nothing is saved before the first load");
  await store.refresh();
  assert.equal(switched.length, 0, "the first load is not a switch");
  assert.equal(store.state.session, "Graphs");
  await store.flush();
  assert.deepEqual(paths(server.row("Graphs").ws), ["g.md", "early.md"]);
});

// Races: something happens while a request is out.

test("a spot made while a save is out is saved too", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "a.md" } });
  store.do({ op: "spot", pane: "main", path: "a.md", spot: { line: 1 } });
  server.meanwhile = () => store.do({ op: "spot", pane: "main", path: "a.md", spot: { line: 2 } });
  await store.flush();
  await store.flush();
  assert.deepEqual(server.row("").ws.tabs, [{ path: "a.md", line: 2 }]);
  assert.deepEqual(store.state.workspace.tabs, [{ path: "a.md", line: 2 }]);
});

test("a file moved just after its pin is saved, with the answer on its way: the server's rewrite stands", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "Notes/a.md", line: 9 } });
  // The save lands, then the move rewrites it on the server and the app hears of it.
  server.meanwhile = () => server.move("Notes", "Old", store);
  await store.flush();
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md"]);
  await store.flush();
  assert.deepEqual(server.row("").ws.tabs, [{ path: "Old/a.md", line: 9 }]);
  assert.equal(server.row("").version, 2, "the redone move was already there, so it was not saved again");
});

test("a file moved before its pin's save lands, heard of while the save is out: the move is redone", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "Notes/a.md", line: 9 } });
  // The server had no such tab, so the move left its version alone and the save with the old path landed.
  server.before = () => server.moveOnServer("Notes", "Old");
  server.meanwhile = () => store.follow("Notes", "Old");
  await store.flush();
  assert.deepEqual(server.row("").ws.tabs, [{ path: "Old/a.md", line: 9 }]);
  assert.equal(server.row("").version, 2, "the pin, then the move redone");
});

test("a file moved before its pin's save lands, heard of after the answer: the move is still redone", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "Notes/a.md", line: 9 } });
  server.before = () => server.moveOnServer("Notes", "Old");
  await store.flush();
  // The app is idle when the event comes, but the server holds the old path.
  store.follow("Notes", "Old");
  await store.flush();
  assert.deepEqual(server.row("").ws.tabs, [{ path: "Old/a.md", line: 9 }]);
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md"]);
});

test("a file moved while a save of other changes is out: the server's rewrite makes the save stale and both survive", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "Notes/a.md" } });
  await store.flush();
  store.do({ op: "pin", place: { path: "b.md" } });
  // The move lands first on the server, then the save arrives with the old path and a stale version.
  const put = server.put.bind(server);
  let moved = false;
  server.put = (s, base, w) => {
    if (!moved) {
      moved = true;
      server.move("Notes", "Old", store);
    }
    return put(s, base, w);
  };
  await store.flush();
  await store.flush();
  server.put = put;
  assert.deepEqual(paths(server.row("").ws), ["Old/a.md", "b.md"]);
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md", "b.md"]);
});

test("a move while a load is out: the copy that arrives predates it, and the move is redone on it", async () => {
  const { server, store } = await loaded();
  server.rows.set("", { ws: ws(["Notes/a.md"], "Notes/a.md"), version: 5 });
  server.meanwhile = () => server.move("Notes", "Old", store);
  await store.refresh();
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md"]);
  assert.equal(store.state.workspace.main?.path, "Old/a.md");
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["Old/a.md"]);
});

test("a move while entering a session: its copy predates the move, and the move is redone on it", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  server.rows.set("Graphs", { ws: ws(["Notes/a.md"]), version: 1 });
  server.meanwhile = () => server.move("Notes", "Old", store);
  await store.enter("Graphs");
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md"]);
  await store.flush();
  assert.deepEqual(paths(server.row("Graphs").ws), ["Old/a.md"]);
});

test("nothing waiting and nothing out: a move the server made costs one refused save, and no more", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "Notes/a.md" } });
  await store.flush();
  const before = server.puts;
  server.move("Notes", "Old", store);
  await store.flush();
  assert.equal(server.puts, before + 1, "one save, refused as stale, and the redone move changes nothing");
  assert.equal(server.row("").version, 2, "only the server's rewrite");
  assert.deepEqual(paths(store.state.workspace), ["Old/a.md"]);
  assert.deepEqual(paths(server.row("").ws), ["Old/a.md"]);
  // A move that touches no tab or pane saves nothing.
  server.move("Elsewhere", "Gone", store);
  await store.flush();
  assert.equal(server.puts, before + 1);
});

test("a session folder renamed while a save is out: the save is redone under the new name", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Old");
  await store.enter("Old");
  store.do({ op: "pin", place: { path: "Sessions/Old/Recap.md" } });
  // The rename lands before the save, so the save names a session that no longer exists.
  const put = server.put.bind(server);
  let renamed = false;
  server.put = (s, base, w) => {
    if (!renamed) {
      renamed = true;
      server.move("Sessions/Old", "Sessions/New", store);
    }
    return put(s, base, w);
  };
  await store.flush();
  await store.flush();
  server.put = put;
  assert.equal(store.state.session, "New");
  assert.deepEqual(paths(server.row("New").ws), ["Sessions/New/Recap.md"]);
  assert.equal(server.rows.has("Old"), false);
});

test("a session folder renamed while in it, with nothing out", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Old");
  await store.enter("Old");
  server.move("Sessions/Old", "Sessions/New", store);
  assert.equal(store.state.session, "New");
  // A move inside the session's folder is not a rename.
  server.move("Sessions/New/Recap.md", "Sessions/New/Notes/Recap.md", store);
  assert.equal(store.state.session, "New");
  store.do({ op: "pin", place: { path: "Sessions/New/Notes/Recap.md" } });
  await store.flush();
  assert.deepEqual(paths(server.row("New").ws), ["Sessions/New/Notes/Recap.md"]);
});

test("a session renamed before a save lands, with its event still to come: saved under the new name, no switch", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Old");
  await store.enter("Old");
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  store.do({ op: "pin", place: { path: "Sessions/Old/Recap.md" } });
  store.do({ op: "pin", place: { path: "x.md" } });
  server.before = () => server.moveOnServer("Sessions/Old", "Sessions/New");
  await store.flush();
  assert.equal(store.state.session, "New", "the server said where the save went");
  assert.deepEqual(paths(server.row("New").ws), ["Sessions/Old/Recap.md", "x.md"]);
  // Then the event comes, and the pin made under the old name follows.
  store.follow("Sessions/Old", "Sessions/New");
  await store.flush();
  assert.deepEqual(paths(server.row("New").ws), ["Sessions/New/Recap.md", "x.md"]);
  assert.equal(switched.length, 0, "a rename is not a switch");
  assert.equal(server.rows.has("Old"), false);
});

test("the same file in both panes keeps a spot for each, even when the save is redone", async () => {
  const { server, store } = await loaded();
  store.do({ op: "show", pane: "main", place: { path: "a.md" } });
  store.do({ op: "show", pane: "side", place: { path: "a.md" } });
  store.do({ op: "spot", pane: "main", path: "a.md", spot: { line: 5 } });
  store.do({ op: "spot", pane: "side", path: "a.md", spot: { line: 90 } });
  // Another device saves first, so the changes are redone from the ops.
  server.rows.set("", { ws: ws(["other.md"]), version: 1 });
  await store.flush();
  assert.deepEqual(server.row("").ws.main, { path: "a.md", line: 5 });
  assert.deepEqual(server.row("").ws.side, { path: "a.md", line: 90 });
});

test("a change made while entering belongs to the workspace left, not the one entered", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  server.meanwhile = () => store.do({ op: "pin", place: { path: "old-page.md" } });
  await store.enter("Graphs");
  await store.flush();
  assert.deepEqual(paths(store.state.workspace), []);
  assert.deepEqual(paths(server.row("Graphs").ws), []);
});

test("a load that finds the entered session gone reports it, even with nothing else to switch", async () => {
  const { server, store } = await loaded();
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  // Entered and deleted elsewhere while this window still showed the usual tabs.
  server.current = "Graphs";
  await store.refresh();
  assert.equal(store.state.session, "");
  assert.equal(switched.length, 1);
  assert.equal(switched[0].left, "Graphs");
});

test("entering a session deleted meanwhile is refused and changes nothing", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "mine.md" } });
  await assert.rejects(store.enter("Nope"), Gone);
  assert.equal(store.state.session, "");
  assert.equal(server.current, "");
  assert.deepEqual(paths(store.state.workspace), ["mine.md"]);
});

test("stale three times in a row: the next save starts from the newest copy and lands", async () => {
  const { server, store } = await loaded();
  const put = server.put.bind(server);
  let others = 3;
  server.put = (s, base, w) => {
    // Another device saves just before each of these.
    if (others-- > 0) {
      const r = server.row("");
      server.rows.set("", { ws: apply(r.ws, { op: "pin", place: { path: `other${others}.md` } }), version: r.version + 1 });
    }
    return put(s, base, w);
  };
  store.do({ op: "pin", place: { path: "mine.md" } });
  await store.flush();
  assert.equal(paths(server.row("").ws).includes("mine.md"), false, "three tries, all stale");
  await store.flush();
  server.put = put;
  assert.deepEqual(paths(server.row("").ws), ["other2.md", "other1.md", "other0.md", "mine.md"]);
});

test("a page closing before the first load sends nothing", async () => {
  const server = new FakeServer();
  server.concurrent = true;
  server.rows.set("", { ws: ws(["saved.md"]), version: 3 });
  const store = new WorkspaceStore(server, 10_000);
  const loading = store.refresh();
  await tick(); // the load is out
  store.do({ op: "pin", place: { path: "early.md" } });
  store.flushOnClose();
  assert.equal(server.puts, 0, "an empty copy must not be saved over the real one");
  await loading;
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["saved.md", "early.md"]);
});

test("a page closing while a save is out sends what is waiting at once", async () => {
  const { server, store } = await loaded();
  server.concurrent = true;
  store.do({ op: "pin", place: { path: "a.md" } });
  const first = store.flush();
  await tick();
  store.do({ op: "pin", place: { path: "b.md" } });
  store.flushOnClose();
  assert.equal(server.puts, 2, "sent without waiting for the save that is out");
  await first;
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["a.md", "b.md"]);
});

test("saves, loads and switches started together run one at a time and end consistent", async () => {
  const { server, store } = await loaded();
  server.sessions.add("Graphs");
  store.do({ op: "pin", place: { path: "mine.md" } });
  const switched: Snapshot[] = [];
  store.onSwitch = (s) => switched.push(s);
  // Started in one go: the fake server fails if two are ever out at once.
  const entering = store.enter("Graphs");
  store.do({ op: "pin", place: { path: "late.md" } }); // made in the default workspace before the switch lands
  const work = [store.flush(), store.refresh(), entering, store.flush(), store.refresh()];
  await Promise.all(work);
  assert.equal(store.state.session, "Graphs");
  assert.equal(server.current, "Graphs");
  assert.deepEqual(paths(server.row("").ws), ["mine.md", "late.md"], "the default's changes were saved before the switch");
  assert.deepEqual(store.state.workspace, emptyWorkspace(), "none of them leak into the session");
  assert.equal(switched.length, 0, "the store's own switch is not reported as another window's");
});

test("a save that fails part way leaves nothing half done", async () => {
  const { server, store } = await loaded();
  store.do({ op: "pin", place: { path: "a.md" } });
  server.offline = true;
  const first = store.flush();
  store.do({ op: "pin", place: { path: "b.md" } });
  await assert.rejects(first);
  server.offline = false;
  await store.flush();
  assert.deepEqual(paths(server.row("").ws), ["a.md", "b.md"]);
  assert.equal(server.row("").version, 1, "one save, after the failed one");
});

test("a file opened in the first pane changes places with its copy in the second", () => {
  const at = (main: string | null, side: string | null) => beside(ws([], main, side), "Notes.md")?.path;
  assert.equal(at("a.pdf", "Notes.md"), "a.pdf");
  assert.equal(at("a.pdf", "b.pdf"), "b.pdf");
  assert.equal(at("Notes.md", "Notes.md"), undefined);
  assert.equal(at("Notes.md", "a.pdf"), "a.pdf");
  assert.equal(at(null, "Notes.md"), undefined);
  assert.equal(at("a.pdf", null), undefined);
});
