// /files/<path>: a folder, a note or a file viewer, kept current and followed when it moves.

import { useCallback, useContext, useEffect, useRef, useState } from "react";
import { PaneContext } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, ApiError, actorName, why, type FileData, type FolderData } from "../lib/api.ts";
import { dropDraft, useDraft, type Draft } from "../lib/drafts.ts";
import { useVaultEvents, parents, touches } from "../lib/events.ts";
import { fileUrl, kindOf } from "../lib/paths.ts";
import { navigate } from "../lib/router.ts";
import { FileViewer } from "./FileViewer.tsx";
import { FolderView } from "./Folder.tsx";
import { DraftNotice, NoteView } from "./Note.tsx";

type Loaded = { type: "folder"; data: FolderData } | { type: "file"; data: FileData };

export function FileRoute({ path, hash }: { path: string; hash: string }) {
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [error, setError] = useState<{ status: number; why?: string } | null>(null);
  const pane = useContext(PaneContext);
  const seq = useRef(0);
  // While a note is in the editor, the editor follows changes to it and Done fetches it again.
  // Fetching on its own autosaves would only repeat what the editor already has.
  const editing = useRef(false);

  const load = useCallback(() => {
    const id = ++seq.current;
    api.get(path).then(
      (d) => {
        if (id !== seq.current) return;
        setLoaded("entries" in d ? { type: "folder", data: d } : { type: "file", data: d as FileData });
        setError(null);
      },
      (e) => {
        if (id !== seq.current) return;
        setError({ status: e instanceof ApiError ? e.status : 0 });
      },
    );
  }, [path]);
  useEffect(load, [load]);

  useVaultEvents((e) => {
    if (e.type === "reconnect") {
      if (!editing.current) load();
      return;
    }
    const c = e.change;
    // This item, or a folder holding it, moved: follow it. The side pane's place followed already.
    if (c.op === "move" && c.to && (c.path === path || (c.folder && path.startsWith(c.path + "/")))) {
      if (pane === "main") navigate(fileUrl(c.to + path.slice(c.path.length)), { replace: true });
      return;
    }
    if (c.op === "delete" && (c.path === path || (c.folder && path.startsWith(c.path + "/")))) {
      setLoaded(null);
      setError({ status: 404, why: c.actor === "web" ? "It was moved to the trash." : `${actorName(c.actor)} moved it to the trash.` });
      return;
    }
    if (editing.current) return;
    const folder = loaded?.type === "folder" || path === "";
    if (touches(c, path) || (folder && parents(c).includes(path))) load();
  });

  if (error) return <Missing path={path} status={error.status} why={error.why} reload={load} />;
  if (!loaded) return <><Bar path={path} /><div className="page"><div className="loading" /></div></>;
  if (loaded.type === "folder") return <FolderView folder={loaded.data} reload={load} />;
  if (kindOf(path) === "markdown" && typeof loaded.data.text === "string") {
    return <NoteView file={loaded.data} hash={hash} reload={load} onEditing={(on) => (editing.current = on)} />;
  }
  return <FileViewer file={loaded.data} hash={hash} />;
}

function Missing({ path, status, why: reason, reload }: { path: string; status: number; why?: string; reload: () => void }) {
  const draft = useDraft(path);
  const putBack = async (d: Draft) => {
    try {
      await api.write(path, d.text);
      dropDraft(path);
      reload();
    } catch (e) {
      toast(why(e));
    }
  };
  return (
    <>
      <Bar path={path} />
      <div className="page">
        <div className="page-error">
          {status === 404 && draft && <DraftNotice path={path} draft={draft} open={() => putBack(draft)} action="Save as a new note" />}
          {status === 404 ? (
            <>
              <h1>Nothing is here</h1>
              <p>{reason ?? "There is no file or folder at this address. It may have been renamed, moved or deleted."}</p>
            </>
          ) : status === 400 ? (
            <>
              <h1>This is not a vault path</h1>
              <p>Check the address and try again.</p>
            </>
          ) : (
            <>
              <h1>This could not be opened</h1>
              <p>The server did not answer. Check your connection and reload the page.</p>
            </>
          )}
          <p><a href="/files/">Go to your files</a></p>
        </div>
      </div>
    </>
  );
}
