// Tells the server what this window shows, so Claude can ask what "this slide" is. The server keeps
// it in memory only. Sent shortly after a change, and at once when the window goes out of view.

import { api, type Viewed, type Viewing } from "./api.ts";
import { movePick, onPick, pickedCell } from "./cell.ts";
import { onVaultEvent, windowId } from "./events.ts";
import { linesInView, pageNow, watchReaders, workspace } from "./tabs.ts";
import { moved, type Pane } from "./workspace.ts";

const PAUSE_MS = 800;

interface Now {
  main: Viewed | null;
  split: boolean;
  panel: Viewed | null;
}

const now: Now = { main: null, split: false, panel: null };
let sent = "";
let timer: ReturnType<typeof setTimeout> | undefined;

/** Changes what this window says it shows. */
export function viewing(part: Partial<Now>) {
  Object.assign(now, part);
  later();
}

const at = (pane: Pane, path: string): Viewed => ({ path, page: pageNow(pane, path), ...linesInView(pane, path) });

function report(): Viewing {
  const ws = workspace.get().workspace;
  const { main, split, panel } = now;
  const side = split && ws.side ? at("side", ws.side.path) : null;
  const cell = pickedCell();
  return {
    window: windowId,
    visible: document.visibilityState === "visible",
    main: main?.path ? { ...main, ...at("main", main.path) } : main,
    side,
    panel,
    selected: cell && (cell.path === main?.path || cell.path === side?.path) ? { path: cell.path, question: cell.question, box: cell.box } : null,
  };
}

function later() {
  clearTimeout(timer);
  timer = setTimeout(send, PAUSE_MS);
}

function send(leaving = false) {
  clearTimeout(timer);
  const r = { ...report(), ...(leaving && { visible: false }) };
  const key = JSON.stringify(r);
  if (key === sent) return;
  sent = key;
  api.viewing(r, !r.visible).catch(() => {
    sent = ""; // the next change sends it again
  });
}

/** Keeps the server told while the app is open. */
export function watchViewing(): () => void {
  const stops = [workspace.subscribe(later), onPick(later), onVaultEvent((e) => {
    if (e.type === "change") {
      const { op, path, to } = e.change;
      if (op === "move" && to) movePick((p) => moved(p, path, to));
      return;
    }
    sent = ""; // a server that restarted knows nothing
    later();
  })];
  watchReaders(later);
  const seen = () => send();
  const left = () => send(true);
  document.addEventListener("scroll", later, { capture: true, passive: true }); // of any pane
  document.addEventListener("visibilitychange", seen);
  window.addEventListener("pagehide", left);
  return () => {
    for (const stop of stops) stop();
    watchReaders(() => {});
    clearTimeout(timer);
    document.removeEventListener("scroll", later, { capture: true });
    document.removeEventListener("visibilitychange", seen);
    window.removeEventListener("pagehide", left);
  };
}
