// Claude's requests to show something and the reports of what is in view, in just enough of a browser.

import assert from "node:assert/strict";
import { after, beforeEach, mock, test } from "node:test";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import type { Notice, Stop } from "../lib/shown.ts";

const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)), configFile: false, logLevel: "error", appType: "custom",
  server: { middlewareMode: true, ws: false, watch: null }, optimizeDeps: { noDiscovery: true },
});
after(() => vite.close());

const page = Object.assign(new EventTarget(), { visibilityState: "visible", focused: true, hasFocus: () => page.focused, cookie: "" });
class Stream extends EventTarget {
  static CLOSED = 2;
  static last: Stream;
  readyState = 1;
  url: string;
  constructor(url: string) {
    super();
    this.url = url;
    Stream.last = this;
  }
  close() {
    this.readyState = Stream.CLOSED;
  }
}
const sent: { url: string; body: any }[] = [];
const place = (path: string) => new Response(JSON.stringify({ path, line: 3 }));
const usual = () => place("n.md");
let answer: () => Response | Promise<Response> = usual;
Object.assign(globalThis, {
  window: Object.assign(new EventTarget(), { location: { pathname: "/", hash: "", search: "" }, history: {} }), document: page, EventSource: Stream,
  fetch: async (url: string, init: RequestInit) => {
    sent.push({ url, body: JSON.parse(String(init.body)) });
    return answer();
  },
});
const { connectEvents, disconnectEvents, onVaultEvent, windowId } = await vite.ssrLoadModule("/src/lib/events.ts") as typeof import("../lib/events.ts");
const { watchShows } = await vite.ssrLoadModule("/src/lib/show.ts") as typeof import("../lib/show.ts");
const { viewing, watchViewing } = await vite.ssrLoadModule("/src/lib/viewing.ts") as typeof import("../lib/viewing.ts");
const { pick } = await vite.ssrLoadModule("/src/lib/cell.ts") as typeof import("../lib/cell.ts");
const { recordSpot, returnTo, savedSpot, setPage } = await vite.ssrLoadModule("/src/lib/tabs.ts") as typeof import("../lib/tabs.ts");
const { ShownContext, ShownNotice } = await vite.ssrLoadModule("/src/app/Shown.tsx") as typeof import("./Shown.tsx");
const { PaneContext } = await vite.ssrLoadModule("/src/app/context.tsx") as typeof import("./context.tsx");
mock.timers.enable({ apis: ["setTimeout", "Date"], now: 1e12 });

const show = (id: string) => Stream.last.dispatchEvent(new MessageEvent("show", { data: JSON.stringify({ id, path: "n.md" }) }));
const settle = () => new Promise((r) => setImmediate(r));
const see = (state: string) => {
  page.visibilityState = state;
  page.dispatchEvent(new Event("visibilitychange"));
};

let stop = () => {};
let opened: unknown[] = [];
const watch = (editing = false) => {
  stop = watchShows(() => editing, (t, offered) => opened.push([t.path, offered]));
};
beforeEach(async () => {
  stop();
  await settle();
  disconnectEvents();
  see("visible");
  page.focused = true;
  sent.length = 0;
  answer = usual;
  opened = [];
  connectEvents();
});

test("the focused window claims at once, and another a little later", async () => {
  assert.equal(Stream.last.url, "/api/events?window=" + windowId);
  watch();
  show("a");
  mock.timers.tick(0);
  await settle();
  assert.deepEqual(sent, [{ url: "/api/show/a/claim", body: { offered: false } }]);
  assert.deepEqual(opened, [["n.md", false]]);
  page.focused = false;
  show("b");
  mock.timers.tick(99);
  assert.equal(sent.length, 1);
  mock.timers.tick(1000);
  assert.equal(sent.length, 2);
});

test("a hidden window claims once it is in view", () => {
  watch();
  see("hidden");
  show("a");
  mock.timers.tick(60_000);
  assert.equal(sent.length, 0);
  see("visible");
  mock.timers.tick(1000);
  assert.equal(sent.length, 1);
});

test("of two shown close together the newer one stays", async () => {
  let late = (_: Response) => {};
  answer = () => new Promise((r) => { late = r; });
  watch();
  show("a");
  mock.timers.tick(0);
  answer = () => place("newer.md");
  show("b");
  mock.timers.tick(0);
  await settle();
  late(place("older.md"));
  await settle();
  assert.deepEqual(opened, [["newer.md", false]]);
});

test("a claim that did not reach the server is made again, and a refused one is not", async () => {
  answer = () => Promise.reject(new TypeError("network"));
  watch();
  show("a");
  mock.timers.tick(0);
  await settle();
  answer = usual;
  mock.timers.tick(5000);
  mock.timers.tick(0);
  await settle();
  assert.deepEqual(opened, [["n.md", false]]);
  answer = () => new Response(JSON.stringify({ code: "claimed" }), { status: 409 });
  show("b");
  mock.timers.tick(0);
  await settle();
  mock.timers.tick(60_000);
  await settle();
  assert.equal(sent.length, 3);
});

test("a pane being edited says it only offers", async () => {
  watch(true);
  show("a");
  mock.timers.tick(0);
  await settle();
  assert.deepEqual(sent[0].body, { offered: true });
  assert.deepEqual(opened, [["n.md", true]]);
});

test("one that came before the app was ready still opens, but not after signing out", () => {
  show("a");
  watch();
  mock.timers.tick(0);
  assert.equal(sent.length, 1);
  stop();
  disconnectEvents();
  watch();
  mock.timers.tick(1000);
  assert.equal(sent.length, 1);
});

test("a page that is left lets go of its stream, and takes one again if the reader comes back", () => {
  const left = Stream.last;
  window.dispatchEvent(new Event("pagehide"));
  assert.equal(left.readyState, Stream.CLOSED);
  let again = 0;
  const off = onVaultEvent((e) => e.type === "reconnect" && again++);
  window.dispatchEvent(new Event("pageshow"));
  assert.notEqual(Stream.last, left);
  Stream.last.dispatchEvent(new Event("open"));
  off();
  assert.equal(again, 1, "it reads again what it may have missed");
  disconnectEvents();
  const last = Stream.last;
  window.dispatchEvent(new Event("pageshow"));
  assert.equal(Stream.last, last, "not after signing out");
});

test("the server is told what is in view, and of the way out", async () => {
  stop = watchViewing();
  viewing({ main: { path: "n.md" }, split: false, panel: null });
  pick({ path: "gone.md", question: 1, box: 1, id: "a" });
  mock.timers.tick(1000);
  assert.equal(sent.length, 1);
  assert.deepEqual(sent[0].body, { window: windowId, visible: true, main: { path: "n.md" }, side: null, panel: null, selected: null });
  pick({ path: "n.md", question: 2, box: 0, id: "b" });
  mock.timers.tick(1000);
  assert.deepEqual(sent[1].body.selected, { path: "n.md", question: 2, box: 0 });
  // The same again is not sent, but a server that restarted is told anew.
  pick({ path: "n.md", question: 2, box: 0, id: "b" });
  mock.timers.tick(1000);
  assert.equal(sent.length, 2);
  Stream.last.dispatchEvent(new Event("error"));
  Stream.last.dispatchEvent(new Event("open"));
  mock.timers.tick(1000);
  assert.equal(sent.length, 3);
  // So is one that did not hear it.
  answer = () => new Response("{}", { status: 500 });
  viewing({ panel: { path: "a.pdf", page: 2 } });
  mock.timers.tick(1000);
  await settle();
  viewing({});
  mock.timers.tick(1000);
  assert.deepEqual(sent.slice(3).map((s) => s.body.panel), [{ path: "a.pdf", page: 2 }, { path: "a.pdf", page: 2 }]);
  window.dispatchEvent(new Event("pagehide"));
  assert.equal(sent.at(-1)!.body.visible, false);
});

test("the page is the one this window shows, whatever the shared workspace says", () => {
  stop = watchViewing();
  viewing({ main: { path: "a.pdf" }, split: false, panel: null });
  setPage("main", "a.pdf", 1);
  mock.timers.tick(1000);
  assert.deepEqual(sent.at(-1)!.body.main, { path: "a.pdf", page: 1 });
  setPage("main", "a.pdf", 25);
  mock.timers.tick(1000);
  assert.deepEqual(sent.at(-1)!.body.main, { path: "a.pdf", page: 25 });
  viewing({ main: { path: "b.pdf" } });
  mock.timers.tick(1000);
  assert.deepEqual(sent.at(-1)!.body.main, { path: "b.pdf" }, "not another file's");
});

test("going back is to the exact spot, until the reader moves", () => {
  returnTo("side", "a.md", { line: 9, off: 12 });
  assert.deepEqual(savedSpot("side", "a.md"), { line: 9, off: 12 });
  assert.equal(savedSpot("main", "a.md")?.off, undefined);
  recordSpot("side", "a.md", { line: 20 });
  assert.equal(savedSpot("side", "a.md")?.off, undefined);
});

const from: Stop = { pane: "side", path: "Slides/a.pdf", url: "/", spot: { page: 25 }, panel: null, name: "slide 25" };
const target = { path: "s/Notes.md", line: 3, label: "question 1" };

/** The notice's words, and those of its button. */
function read(n: Partial<Notice>, pane: "main" | "side" = "side"): string[] {
  const notice: Notice = { kind: "shown", pane: "side", here: "s/Notes.md", target, from, ...n };
  const html = renderToStaticMarkup(createElement(ShownContext.Provider, { value: { notice, act: () => {}, dismiss: () => {} } },
    createElement(PaneContext.Provider, { value: pane }, createElement(ShownNotice))));
  return [...html.matchAll(/<span class="shown-what">(.*?)<\/span><button|type="button"><span>(.*?)<\/span>/g)].map((m) => (m[1] ?? m[2]).replace(/<[^>]*>/g, ""));
}

test("the notice says what Claude did and where its button goes", () => {
  assert.deepEqual(read({}), ["Claude opened this for you", "Back to slide 25"]);
  assert.deepEqual(read({ kind: "back" }), ["You are back on slide 25, where you left it", "Return to question 1"]);
  assert.deepEqual(read({ kind: "offer", from: null }), ["Claude has something to show you: question 1", "Open it"]);
  assert.deepEqual(read({ from: { ...from, path: target.path, name: "Notes" } }), ["Claude opened this for you", "Back to where you were"]);
  assert.deepEqual(read({}, "main"), [], "the other pane has none");
});
