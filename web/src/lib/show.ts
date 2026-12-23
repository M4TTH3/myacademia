// Claude's requests to show something. Every window hears of one and the first to claim it opens it:
// the focused window, else the one in view used last. A hidden window claims once it is in view.

import { api, ApiError } from "./api.ts";
import { onShow, type Show } from "./events.ts";
import { claimDelay, type Target } from "./shown.ts";

const RETRY_MS = 2000;

/** Calls open for each request this window wins. offered is asked first: whether it can only be offered. */
export function watchShows(offered: (path: string) => boolean, open: (t: Target, offered: boolean) => void): () => void {
  let waiting: Show | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let used = 0;
  let opened = 0;
  let asked = 0;

  const take = async () => {
    if (!waiting) return;
    const show = waiting;
    const only = offered(show.path);
    const n = ++asked;
    waiting = null;
    try {
      const target = await api.claimShow(show.id, only);
      if (n < opened) return; // a newer one was answered first
      opened = n;
      open(target, only);
    } catch (e) {
      // Refused: another window has it, or it is too old. Else the server was not reached.
      if (e instanceof ApiError || waiting) return;
      waiting = show;
      timer = setTimeout(schedule, RETRY_MS);
    }
  };
  const schedule = () => {
    clearTimeout(timer);
    if (waiting && document.visibilityState === "visible") {
      timer = setTimeout(take, claimDelay(document.hasFocus(), Date.now() - used));
    }
  };
  const touched = () => {
    used = Date.now();
  };
  const stop = onShow((s) => {
    waiting = s;
    schedule();
  });
  document.addEventListener("visibilitychange", schedule);
  window.addEventListener("pointerdown", touched, true);
  window.addEventListener("keydown", touched, true);
  window.addEventListener("wheel", touched, { capture: true, passive: true });
  return () => {
    stop();
    clearTimeout(timer);
    document.removeEventListener("visibilitychange", schedule);
    window.removeEventListener("pointerdown", touched, true);
    window.removeEventListener("keydown", touched, true);
    window.removeEventListener("wheel", touched, true);
  };
}
