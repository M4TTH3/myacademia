// Claude's requests to show something. Every window hears of one and the first to claim it opens it:
// the focused window, else the one in view used last. A hidden window claims once it is in view.

import { api } from "./api.ts";
import { onShow, type Show } from "./events.ts";
import { claimDelay, type Target } from "./shown.ts";

/** Calls open for each request this window wins. offered is asked first: whether it can only be offered. */
export function watchShows(offered: (path: string) => boolean, open: (t: Target, offered: boolean) => void): () => void {
  let waiting: Show | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let used = 0;

  const take = async () => {
    if (!waiting) return;
    const { id, path } = waiting;
    const only = offered(path);
    waiting = null;
    try {
      open(await api.claimShow(id, only), only);
    } catch {
      // Another window has it, or it is too old.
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
