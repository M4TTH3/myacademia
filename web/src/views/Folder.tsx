// A folder, as in the prototype's CS451 page.

import { useEffect, useRef, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { confirmDialog } from "../components/Dialog.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { Menu } from "../components/Menu.tsx";
import { ApiError, upload, type Entry, type FolderData } from "../lib/api.ts";
import { createFolder, createNote, deleteItem, renameItem } from "../lib/actions.ts";
import { baseName, displayName, downloadUrl, fileUrl, kindOf } from "../lib/paths.ts";
import { byFraction, usePlace } from "../lib/tabs.ts";
import { relative } from "../lib/time.ts";

interface Progress { count: number; fraction: number }

export function FolderView({ folder, reload }: { folder: FolderData; reload: () => void }) {
  const { courseClass } = useApp();
  const path = folder.path;
  const root = path === "";
  usePlace(path, byFraction);
  const picker = useRef<HTMLInputElement>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [problem, setProblem] = useState("");
  const [dragging, setDragging] = useState(false);
  const entries = folder.entries.filter((e) => !e.name.startsWith("."));
  const folders = entries.filter((e) => e.type === "folder").length;

  const send = async (files: File[]) => {
    if (!files.length) return;
    setProblem("");
    // The server takes up to 100 files a request.
    for (let i = 0; i < files.length; i += 100) {
      const batch = files.slice(i, i + 100);
      const ok = await sendBatch(batch);
      if (!ok) break;
    }
    reload();
  };

  const sendBatch = async (files: File[], baseHashes?: Record<string, string>): Promise<boolean> => {
    setProgress({ count: files.length, fraction: 0 });
    try {
      await upload(path, files, (fraction) => setProgress({ count: files.length, fraction }), baseHashes);
      setProgress(null);
      return true;
    } catch (e) {
      setProgress(null);
      if (!(e instanceof ApiError)) return false;
      const refused = (e.body.files as { name: string; code: string; error: string; currentHash?: string }[] | undefined) ?? [];
      if (e.code === "upload_refused" && refused.length && refused.every((f) => f.code === "exists" && f.currentHash) && !baseHashes) {
        const names = refused.map((f) => f.name);
        const ok = await confirmDialog({
          title: names.length === 1 ? `Replace ${names[0]}?` : `Replace ${names.length} files?`,
          body: names.length === 1
            ? "A file with this name is already in this folder. Uploading replaces it."
            : `These are already in this folder: ${names.join(", ")}. Uploading replaces them.`,
          action: "Replace",
        });
        if (!ok) return false;
        return sendBatch(files, Object.fromEntries(refused.map((f) => [f.name, f.currentHash!])));
      }
      if (e.code === "upload_refused") {
        setProblem(refused.map((f) => `${f.name}: ${f.error}`).join(" "));
      } else if (e.code === "disk_full") {
        setProblem("The server's disk is full, so nothing was uploaded. Free some space on the server, then try again.");
      } else if (e.code === "too_large") {
        const mb = Math.round(Number(e.body.maxBytes ?? 0) / 2 ** 20);
        setProblem(`A file is larger than the ${mb} MB limit. Nothing was uploaded.`);
      } else {
        setProblem(`Nothing was uploaded: ${e.message}`);
      }
      return false;
    }
  };

  // Dropping files anywhere on the page uploads them here.
  useEffect(() => {
    let depth = 0;
    const hasFiles = (e: DragEvent) => !!e.dataTransfer && [...e.dataTransfer.types].includes("Files");
    const enter = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth++;
      setDragging(true);
    };
    const leave = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (!depth) setDragging(false);
    };
    const over = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault();
    };
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth = 0;
      setDragging(false);
      send([...(e.dataTransfer?.files ?? [])]);
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragleave", leave);
    window.addEventListener("dragover", over);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("dragover", over);
      window.removeEventListener("drop", drop);
    };
  }, [path]);

  const title = root ? "Files" : folder.name;
  const files = entries.length - folders;
  const sub = entries.length === 0 ? "" : [folders && `${folders} folder${folders === 1 ? "" : "s"}`, files && `${files} file${files === 1 ? "" : "s"}`].filter(Boolean).join(", ");

  return (
    <>
      <Bar path={path} />
      <div className="page">
        <h1 className="page-title">{title}</h1>
        {sub && <p className="page-sub">{sub}</p>}
        <div className="toolbar">
          <button className="btn btn-primary" type="button" onClick={() => picker.current?.click()} disabled={!!progress}>
            <Icon name="upload" />Upload
          </button>
          <input ref={picker} type="file" multiple hidden onChange={(e) => {
            send([...(e.target.files ?? [])]);
            e.target.value = "";
          }} />
          <button className="btn" type="button" onClick={() => createNote(path)}><Icon name="plus" />New note</button>
          <button className="btn" type="button" onClick={() => createFolder(path)}><Icon name="folder" />New folder</button>
          {!root && <a className="btn" href={downloadUrl(path)} download><Icon name="download" />Download as .zip</a>}
        </div>
        {progress && (
          <div className="notice" role="status">
            <span>Uploading {progress.count === 1 ? "1 file" : `${progress.count} files`}… {Math.round(progress.fraction * 100)}%</span>
            <div className="progress"><span style={{ width: `${progress.fraction * 100}%` }} /></div>
          </div>
        )}
        {problem && (
          <div className="notice is-strong" role="alert">
            <span>{problem}</span>
            <button className="btn btn-quiet" type="button" onClick={() => setProblem("")}>Dismiss</button>
          </div>
        )}
        {entries.length === 0 ? (
          <div className="empty-state">
            <p>This folder is empty. Drop files here, or add a note.</p>
          </div>
        ) : (
          <table className="listing">
            <thead><tr><th>Name</th><th className="hide-sm">Changed</th><th><span className="sr-only">Actions</span></th></tr></thead>
            <tbody>
              {entries.map((e) => <Row key={e.path} entry={e} course={root ? "" : courseClass(e.path)} />)}
            </tbody>
          </table>
        )}
      </div>
      {dragging && <div className="drop-zone" aria-hidden="true">Drop to upload to {title}</div>}
    </>
  );
}

function Row({ entry, course }: { entry: Entry; course: string }) {
  const folder = entry.type === "folder";
  const k = folder ? "folder" : kindOf(entry.path);
  const isCourse = folder && course && entry.path.split("/").length === 2;
  return (
    <tr>
      <td>
        <a href={fileUrl(entry.path)} className={isCourse ? course : undefined}>
          <Icon name={kindIcon(k)} />
          <span>{k === "markdown" ? displayName(entry.path) : entry.name}</span>
        </a>
      </td>
      <td className="hide-sm muted">{relative(entry.modified)}</td>
      <td>
        <span className="actions">
          <a className="btn icon-btn" href={downloadUrl(entry.path)} download
            aria-label={folder ? `Download ${entry.name} as .zip` : `Download ${baseName(entry.path)}`}
            title={folder ? "Download as .zip" : "Download"}>
            <Icon name="download" />
          </a>
          <Menu label={`More actions for ${entry.name}`}>
            <button type="button" onClick={() => renameItem(entry.path, folder)}><Icon name="edit" />Rename or move</button>
            <button type="button" onClick={() => deleteItem(entry.path, folder)}><Icon name="trash" />Delete</button>
          </Menu>
        </span>
      </td>
    </tr>
  );
}
