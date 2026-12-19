import { useEffect, useState } from "react";

export interface LazyModule<T> {
  value?: T;
  failed?: boolean;
  load(): Promise<T>;
}

/** A module fetched on first use, so it stays out of the main bundle. */
export function lazyModule<T>(fetch: () => Promise<T>): LazyModule<T> {
  let pending: Promise<T> | undefined;
  const m: LazyModule<T> = {
    load: () => (pending ??= fetch().then(
      (v) => (m.value = v),
      (e) => {
        m.failed = true;
        reloadForUpgrade();
        throw e;
      },
    )),
  };
  return m;
}

/** The module: undefined while it loads, null if it could not be fetched. */
export function useModule<T>(m: LazyModule<T>): T | null | undefined {
  const [, loaded] = useState(0);
  useEffect(() => {
    if (m.value === undefined && !m.failed) m.load().then(() => loaded(1), () => loaded(2));
  }, [m]);
  return m.failed ? null : m.value;
}

// A tab opened before an upgrade asks for chunks the new build no longer has. Loading the page again
// gets the new build. At most once a minute, so a server that keeps failing does not loop.
function reloadForUpgrade() {
  if (!navigator.onLine) return;
  try {
    if (Date.now() - Number(sessionStorage.getItem("reloaded-at")) < 60_000) return;
    sessionStorage.setItem("reloaded-at", String(Date.now()));
  } catch {
    return;
  }
  location.reload();
}
