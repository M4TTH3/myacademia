// Deleting keeps an item's path under .trash/. So a trash folder whose path still exists in the vault
// only holds things deleted from inside it, and any other trash folder was itself deleted.

import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, ApiError, why, type Entry } from "../lib/api.ts";
import { useVaultEvents } from "../lib/events.ts";
import { displayName, fileUrl, kindOf, parentOf } from "../lib/paths.ts";

const TRASH = ".trash";

interface Item {
  entry: Entry;
  home: string; // where it goes back to
}

/** A trashed path without .trash/ and the " (2)" a name clash added. */
function homeOf(p: string, folder: boolean): string {
  const rest = p.slice(TRASH.length + 1);
  return folder ? rest.replace(/ \(\d+\)$/, "") : rest.replace(/ \(\d+\)(\.[^./]*)?$/, "$1");
}

export function TrashView() {
  const { folders, treeLoaded } = useApp();
  const [items, setItems] = useState<Item[] | null>(null);
  const [problem, setProblem] = useState("");
  const seq = useRef(0);

  const load = useCallback(async () => {
    const id = ++seq.current;
    const found: Item[] = [];
    const walk = async (dir: string) => {
      let listing;
      try {
        listing = await api.get(dir);
      } catch {
        return; // no trash yet
      }
      if (!("entries" in listing)) return;
      for (const e of listing.entries) {
        const home = homeOf(e.path, e.type === "folder");
        if (e.type === "folder" && folders.has(home)) await walk(e.path);
        else found.push({ entry: e, home });
      }
    };
    await walk(TRASH);
    if (id === seq.current) setItems(found);
  }, [folders]);

  useEffect(() => {
    if (treeLoaded) load();
  }, [load, treeLoaded]);
  useVaultEvents((e) => {
    if (e.type === "reconnect" || e.change.op === "delete" || e.change.path.startsWith(TRASH + "/")) load();
  });

  const restore = async (it: Item) => {
    setProblem("");
    try {
      await api.move(it.entry.path, it.home, it.entry.type === "folder" ? undefined : await api.hashOf(it.entry.path));
      toast(`Restored to ${parentOf(it.home) || "the top folder"}`);
    } catch (e) {
      setProblem(e instanceof ApiError && e.code === "exists"
        ? `Something is already at ${it.home}. Rename or move it, then restore again.`
        : why(e));
    }
  };

  return (
    <>
      <Bar here="Trash" />
      <div className="page trash">
        <h1 className="page-title">Trash</h1>
        <p className="page-sub">What was deleted. Restore an item to put it back where it was.</p>
        {problem && <div className="notice is-strong" role="alert"><span>{problem}</span></div>}
        {items === null ? (
          <div className="loading" />
        ) : items.length === 0 ? (
          <div className="empty-state"><p>The trash is empty.</p></div>
        ) : (
          <table className="listing">
            <thead><tr><th>Name</th><th className="hide-sm">Was in</th><th><span className="sr-only">Actions</span></th></tr></thead>
            <tbody>
              {items.map((it) => {
                const folder = it.entry.type === "folder";
                const dir = parentOf(it.home);
                return (
                  <tr key={it.entry.path}>
                    <td>
                      <span className="trash-name">
                        <Icon name={kindIcon(folder ? "folder" : kindOf(it.home))} />
                        {folder ? it.entry.name : displayName(it.entry.path)}
                      </span>
                    </td>
                    <td className="hide-sm muted">{dir ? <a href={fileUrl(dir)} className="plain">{dir}</a> : "Files"}</td>
                    <td><button className="btn btn-quiet" type="button" onClick={() => restore(it)}><Icon name="restore" />Restore</button></td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}
