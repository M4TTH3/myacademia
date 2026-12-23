// A note opens in read mode. Edit mode holds the edit lease, saves on a pause, Ctrl/Cmd-S and Done,
// and never writes over someone else's change without asking.

import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { PaneContext, ScrollRoot, useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import type { EditorHandle } from "../components/Editor.tsx";
import { Diff } from "../components/Diff.tsx";
import { FileMenu, Menu } from "../components/Menu.tsx";
import { PinButton } from "../components/Tabs.tsx";
import { toast } from "../components/Toasts.tsx";
import { takeEditRequest } from "../lib/actions.ts";
import { api, ApiError, actorName, diskFull, upload, why, type Backlink, type FileData } from "../lib/api.ts";
import { draftOf, dropDraft, keepDraft, lasts, useDraft, type Draft } from "../lib/drafts.ts";
import { touches, useVaultEvents } from "../lib/events.ts";
import { lazyModule, useModule } from "../lib/lazy.ts";
import { sessionUrl, useTouching } from "../lib/sessions.ts";
import { followPick } from "../lib/cell.ts";
import { editingIn, editorLocator, noteLocator, reveal, showLine, usePlace } from "../lib/tabs.ts";
import { baseName, fileUrl, joinPath, kindOf, lineOf, parentOf, slugify } from "../lib/paths.ts";
import { fullTime } from "../lib/time.ts";
import { parse } from "../markdown/parse.ts";
import { roleCall } from "../markdown/plugins.ts";
import { Markdown, type RenderOptions } from "../markdown/render.tsx";
import type { Problem, TaskInfo } from "../markdown/syntax.ts";
import { setTask, today } from "../markdown/tasks.ts";

const LEASE_RENEW_MS = 45_000;
const AUTOSAVE_MS = 2_000;
const editorLib = lazyModule(() => import("../components/Editor.tsx"));

export function NoteView({ file, hash, reload, onEditing }: {
  file: FileData; hash: string; reload: () => void; onEditing: (on: boolean) => void;
}) {
  // A note just made here opens in the editor, with the cursor after its heading.
  const [fresh] = useState(() => takeEditRequest(file.path));
  const [editing, setEditing] = useState(fresh);
  const [draft, setDraft] = useState<Draft | null>(() => {
    const d = fresh ? draftOf(file.path) : null;
    return d?.text === file.text ? null : d;
  });
  const [refused, setRefused] = useState("");
  const [spent, setSpent] = useState(""); // the hash from before editing: Done goes back to where the reader was
  const path = file.path;
  useEffect(() => {
    onEditing(editing);
    return () => onEditing(false);
  }, [editing]);

  const startEditing = async (from: Draft | null) => {
    setRefused("");
    try {
      await api.lease(path);
      setDraft(from);
      setSpent(hash);
      setEditing(true);
    } catch (e) {
      setRefused(e instanceof ApiError && e.code === "busy"
        ? `${actorName(String(e.body.holder))} is editing this note. You can edit it when they are done.`
        : why(e));
    }
  };

  // A new note opened in edit mode still needs the lease.
  useEffect(() => {
    if (editing) api.lease(path).catch((e) => {
      setEditing(false);
      setRefused(why(e));
    });
  }, []);

  if (editing) {
    return <EditNote file={file} fresh={fresh} draft={draft} done={() => { setEditing(false); reload(); }} />;
  }
  return <ReadNote file={file} hash={hash === spent ? "" : hash} reload={reload} edit={startEditing} refused={refused} />;
}

function ReadNote({ file, hash, reload, edit, refused }: {
  file: FileData; hash: string; reload: () => void; edit: (from: Draft | null) => void; refused: string;
}) {
  const app = useApp();
  const scroller = useContext(ScrollRoot);
  const path = file.path;
  const text = file.text ?? "";
  const draft = useUnsaved(path, file.text);
  const parsed = useMemo(() => parse(text), [text]);
  const [backlinks, setBacklinks] = useState<Backlink[]>([]);
  // Sessions that used this note, and notes that link here. A session's recap linking here is the same session.
  const sessions = useTouching(path);
  const recaps = new Set(sessions.map((x) => x.recap));
  const mentions = backlinks.filter((b) => !recaps.has(b.path));

  const loadBacklinks = useCallback(() => {
    api.links(path).then((r) => setBacklinks(r.backlinks ?? []), () => setBacklinks([]));
  }, [path]);
  useEffect(loadBacklinks, [loadBacklinks]);

  // Another note's links may have changed: refresh "Mentioned in" shortly after.
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  useVaultEvents((e) => {
    if (e.type === "change" && kindOf(e.change.to ?? e.change.path) !== "markdown" && !e.change.folder) return;
    clearTimeout(timer.current);
    timer.current = setTimeout(loadBacklinks, 800);
  });

  // Open at the heading or line the address names, once the note is on the page. Looked up in this pane only.
  const [content, setContent] = useState<HTMLElement | null>(null);
  const lines = useRef<string[]>([]);
  lines.current = useMemo(() => text.split("\n"), [text]);
  const loc = useMemo(() => (content ? noteLocator(content, () => lines.current) : null), [content]);
  useLayoutEffect(() => {
    if (!hash || !scroller || !content || !loc) return;
    const line = lineOf(hash);
    if (line) return showLine(scroller, content, loc, line);
    const find = (id: string) => scroller.querySelector<HTMLElement>("#" + CSS.escape(id));
    const el = find(hash) ?? find(slugify(hash));
    if (!el) return;
    reveal(el);
    el.scrollIntoView({ block: "start" });
  }, [hash, scroller, content, loc]);

  // Otherwise back where it was left.
  usePlace(path, loc, !!hash, text);

  const onTask = useCallback(async (task: TaskInfo, done: boolean) => {
    const next = setTask(text, task.line, done, today());
    if (next === null) return toast("That task is no longer in the note.");
    try {
      await api.write(path, next, file.hash);
    } catch (e) {
      toast(e instanceof ApiError && e.code === "conflict" ? "The note had changed. It is up to date now: tick it again." : why(e));
    }
    reload();
  }, [text, path, file.hash, reload]);

  // Stable, so the note only draws again when it or the file tree changes.
  const opts = useMemo<RenderOptions>(
    () => ({ notePath: path, links: app.links, onTask, cells: true, openSource: app.openSource, ancestors: [path] }),
    [path, app.links, onTask, app.openSource],
  );

  useLayoutEffect(() => followPick(path, parsed.env.headings ?? []), [path, parsed]);

  const outline = (parsed.env.headings ?? []).filter((h) => h.level >= 2 && h.level <= 3);
  const holder = file.lease && file.lease.holder !== "web" ? actorName(file.lease.holder) : "";
  const problems = parsed.env.problems ?? [];
  // Beside the note, or in a menu where there is no room beside it.
  const about = (outline.length > 0 || mentions.length > 0 || sessions.length > 0) && (
    <>
      {outline.length > 0 && (
        <div>
          <h2>On this page</h2>
          <ul>{outline.map((h) => <li key={h.id} className={h.question ? "is-question" : "lvl-" + h.level}><a href={"#" + h.id}>{h.question && <span className="num">{h.question}</span>}{h.text}</a></li>)}</ul>
        </div>
      )}
      {(mentions.length > 0 || sessions.length > 0) && (
        <div>
          <h2>Mentioned in</h2>
          <ul>
            {sessions.map((x) => <li key={"s:" + x.id}><a href={sessionUrl(x.id)} title="A session that used this note">{x.title}</a></li>)}
            {mentions.map((b) => <li key={b.path}><a href={fileUrl(b.path)}>{b.title}</a></li>)}
          </ul>
        </div>
      )}
    </>
  );

  return (
    <>
      <Bar path={path}>
        {about && <Menu label="On this page" icon="outline" className="about">{about}</Menu>}
        <PinButton path={path} />
        <button className="btn" type="button" onClick={() => edit(draft)}>Edit</button>
        <FileMenu path={path} download />
      </Bar>
      <div className="page">
        <div className="read">
          {(draft || holder || refused || problems.length > 0) && (
            <div className="read-top">
              {draft && <DraftNotice path={path} draft={draft} open={() => edit(draft)} />}
              {holder && <p className="lease">{holder} is editing this note. It updates here as they save.</p>}
              {refused && <div className="notice is-strong" role="alert"><span>{refused}</span></div>}
              <Problems problems={problems} />
            </div>
          )}
          <article className="prose" ref={setContent}>
            <Markdown tokens={parsed.tokens} opts={opts} />
          </article>
          {about && <aside className="rail" aria-label="About this note">{about}</aside>}
        </div>
      </div>
    </>
  );
}

/** The text kept for path that its last save missed. text is what the server has: a draft equal to it is let go. */
export function useUnsaved(path: string, text: string | undefined): Draft | null {
  const draft = useDraft(path);
  const same = draft?.text === text;
  useEffect(() => {
    if (draft && same) dropDraft(path);
  }, [path, draft, same]);
  return same ? null : draft;
}

export function DraftNotice({ path, draft, open, action = "Open them" }: {
  path: string; draft: Draft; open: () => void; action?: string;
}) {
  return (
    <div className="notice is-strong" role="status">
      <span>Your changes from {fullTime(draft.at)} were not saved. {lasts(path) ? "They are kept in this browser." : "This browser cannot store them, so they are kept only while this page is open."}</span>
      <span className="notice-actions">
        <button className="btn" type="button" onClick={open}>{action}</button>
        <button className="btn" type="button" onClick={() => dropDraft(path)}>Discard</button>
      </span>
    </div>
  );
}

/** What the syntax check found, by line, so it can be fixed in the editor. */
function Problems({ problems }: { problems: Problem[] }) {
  if (problems.length === 0) return null;
  const shown = problems.slice(0, 12);
  return (
    <div className="notice syntax-notice" role="note">
      <b>{problems.length === 1 ? "One spot is not written in the note syntax." : `${problems.length} spots are not written in the note syntax.`}</b>
      <ul>
        {shown.map((p, i) => <li key={i}><span className="num">Line {p.line}</span>{p.message}</li>)}
        {problems.length > shown.length && <li>And {problems.length - shown.length} more.</li>}
      </ul>
    </div>
  );
}

type Status = "saved" | "unsaved" | "saving" | "failed";

interface Conflict {
  actor: string;
  hash?: string;
}

interface Versions {
  mine: string;
  theirs: string;
  hash: string; // of theirs
}

export function EditNote({ file, fresh, draft, done }: {
  file: FileData; fresh: boolean; draft: Draft | null; done: () => void;
}) {
  const app = useApp();
  const path = file.path;
  const at = useRef(path); // follows a rename, until this view closes
  const cm = useModule(editorLib);
  const pane = useContext(PaneContext);
  useEffect(() => {
    editingIn.add(pane);
    return () => void editingIn.delete(pane);
  }, [pane]);
  const editor = useRef<EditorHandle | null>(null);
  const base = useRef(draft?.base ?? file.hash); // the version the next save replaces
  const saved = useRef(file.text ?? "");
  const kept = useRef(draft?.text); // what this editor's draft holds
  const saving = useRef<Promise<boolean> | null>(null);
  // Versions this editor wrote or accepted. The event for our own save can arrive before the save's
  // answer, so events are judged after the save in flight.
  const known = useRef(new Set([file.hash]));
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [status, setStatus] = useState<Status>("saved");
  const [conflict, setConflict] = useState<Conflict | null>(() =>
    draft && draft.base !== file.hash ? { actor: "", hash: file.hash } : null);
  const [compared, setCompared] = useState<Versions | null>(null);
  useEffect(() => setCompared(null), [conflict]);
  const [problem, setProblem] = useState("");
  const [lease, setLease] = useState("");
  const failing = useRef(false);
  const conflictRef = useRef<Conflict | null>(null);
  conflictRef.current = conflict;
  // The editor keeps the place too, so Edit and Done stay on the same lines. A new note starts at its end.
  const [ready, setReady] = useState(false);
  const loc = useMemo(() => (ready && editor.current ? editorLocator(editor.current) : null), [ready]);
  usePlace(path, loc, fresh);
  // A failed save keeps the text in the editor, so say that it is still here.
  const report = (e: unknown) => setProblem(diskFull(e)
    ? "The server's disk is full, so your latest changes were not saved. They are still here in the editor. Free some space on the server, then try again."
    : why(e));

  /** Keeps text the server does not have in the browser. */
  const keep = () => {
    const text = editor.current?.value();
    if (text === undefined || text === saved.current) return;
    kept.current = text;
    keepDraft(at.current, text, base.current);
  };

  /** Lets this editor's draft go, not one another window kept. */
  const letGo = () => {
    if (draftOf(at.current)?.text === kept.current) dropDraft(at.current);
  };

  /** Saves the editor's text over base, or over the version over names ("Keep yours"). */
  const save = useCallback(async (over?: string): Promise<boolean> => {
    clearTimeout(timer.current);
    while (saving.current) await saving.current;
    const ed = editor.current;
    if (!ed) return true;
    const text = ed.value();
    if (over === undefined) {
      if (text === saved.current) {
        letGo();
        setStatus("saved");
        return true;
      }
      if (conflictRef.current) return false; // the person decides first
    }
    setStatus("saving");
    const run = (async () => {
      try {
        const w = await api.write(at.current, text, over ?? base.current);
        known.current.add(w.hash);
        base.current = w.hash;
        saved.current = text;
        conflictRef.current = null;
        failing.current = false;
        setConflict(null);
        setProblem("");
        if (ed.value() === text) letGo();
        setStatus(ed.value() === text ? "saved" : "unsaved");
        return true;
      } catch (e) {
        failing.current = true;
        keep();
        setStatus("failed");
        if (e instanceof ApiError && e.code === "conflict") setConflict({ actor: "", hash: e.body.currentHash as string | undefined });
        else report(e);
        return false;
      }
    })();
    saving.current = run;
    try {
      return await run;
    } finally {
      saving.current = null;
    }
  }, [path]);

  // The check runs on a pause in typing, not on every key.
  const [problems, setProblems] = useState<Problem[]>(() => parse(file.text ?? "").env.problems ?? []);
  const checkTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(checkTimer.current), []);

  const changed = () => {
    setStatus("unsaved");
    clearTimeout(timer.current);
    timer.current = setTimeout(save, AUTOSAVE_MS);
    clearTimeout(checkTimer.current);
    checkTimer.current = setTimeout(() => {
      if (editor.current) setProblems(parse(editor.current.value()).env.problems ?? []);
      if (conflictRef.current || failing.current) keep();
    }, 600);
  };

  // Hold the lease while editing, and let it go on leaving.
  useEffect(() => {
    const renew = setInterval(() => {
      api.lease(at.current).then(() => setLease(""), (e) => setLease(
        e instanceof ApiError && e.code === "busy"
          ? `${actorName(String(e.body.holder))} took over this note. Your changes since the last save are not saved.`
          : "The edit lease could not be renewed. Check your connection.",
      ));
    }, LEASE_RENEW_MS);
    const leave = () => {
      keep();
      api.release(at.current, true).catch(() => {});
    };
    // A phone can end a hidden page without another event.
    const hide = () => {
      if (document.visibilityState === "hidden") keep();
    };
    const warn = (e: BeforeUnloadEvent) => {
      if (editor.current && editor.current.value() !== saved.current) e.preventDefault();
    };
    window.addEventListener("pagehide", leave);
    window.addEventListener("beforeunload", warn);
    document.addEventListener("visibilitychange", hide);
    return () => {
      clearInterval(renew);
      window.removeEventListener("pagehide", leave);
      window.removeEventListener("beforeunload", warn);
      document.removeEventListener("visibilitychange", hide);
      // Leaving inside the app: save what is left, then let the lease go. The draft stays if that fails.
      keep();
      save().finally(() => api.release(at.current).catch(() => {}));
    };
  }, [path, save]);

  // Someone else changed the file: say so, never replace the text in the editor.
  useVaultEvents((e) => {
    if (e.type === "reconnect") {
      if (failing.current) save();
      return;
    }
    const c = e.change;
    if (c.op === "move" && c.to && touches({ ...c, to: undefined }, at.current)) {
      at.current = c.to + at.current.slice(c.path.length);
      return;
    }
    if (c.path !== at.current || !c.hash) return;
    const judge = () => {
      if (known.current.has(c.hash!)) return;
      setConflict({ actor: c.actor, hash: c.hash });
      keep();
    };
    if (saving.current) saving.current.then(judge);
    else judge();
  });

  const compare = async () => {
    if (compared) return setCompared(null);
    try {
      const f = (await api.get(at.current)) as FileData;
      setCompared({ mine: editor.current?.value() ?? "", theirs: f.text ?? "", hash: f.hash });
    } catch (e) {
      report(e);
    }
  };

  const reloadTheirs = async () => {
    try {
      const f = (await api.get(at.current)) as FileData;
      editor.current?.reset(f.text ?? "");
      setProblems(parse(f.text ?? "").env.problems ?? []);
      known.current.add(f.hash);
      base.current = f.hash;
      saved.current = f.text ?? "";
      conflictRef.current = null;
      failing.current = false;
      letGo();
      setConflict(null);
      setProblem("");
      setStatus("saved");
    } catch (e) {
      report(e);
    }
  };

  const keepMine = async () => {
    try {
      // Over the version the differences show, so a newer one asks again.
      await save(compared?.hash ?? conflict?.hash ?? (await api.hashOf(at.current)));
    } catch (e) {
      report(e);
    }
  };

  const [uploading, setUploading] = useState(false);
  const finish = async () => {
    // A paste still uploading inserts its embed first, so the save includes it.
    setUploading(true);
    await editor.current?.settled();
    setUploading(false);
    if (await save()) done(); // unmounting releases the lease
  };

  // Pasted and dropped files go to the nearest Attachments folder up the tree, or a new one beside the note.
  const onFiles = async (files: File[]): Promise<string> => {
    let target = joinPath(parentOf(path), "Attachments");
    for (let dir = parentOf(path); ; dir = parentOf(dir)) {
      if (app.folders.has(joinPath(dir, "Attachments"))) {
        target = joinPath(dir, "Attachments");
        break;
      }
      if (!dir) break;
    }
    let taken = new Set<string>();
    try {
      const listing = await api.get(target);
      if ("entries" in listing) taken = new Set(listing.entries.map((e) => e.name.toLowerCase()));
    } catch {
      // the folder is new
    }
    // Obsidian's name for a pasted image: the local time, to the second.
    const d = new Date();
    const two = (n: number) => String(n).padStart(2, "0");
    const stamp = `${d.getFullYear()}${two(d.getMonth() + 1)}${two(d.getDate())}${two(d.getHours())}${two(d.getMinutes())}${two(d.getSeconds())}`;
    const named = files.map((f) => {
      const ext = f.name.includes(".") ? f.name.slice(f.name.lastIndexOf(".")) : f.type === "image/png" ? ".png" : "";
      let name = /^image\.\w+$/i.test(f.name) || !f.name ? `Pasted image ${stamp}${ext}` : f.name;
      const stem = name.slice(0, name.length - ext.length);
      for (let n = 1; taken.has(name.toLowerCase()); n++) name = `${stem} ${n}${ext}`;
      taken.add(name.toLowerCase());
      return name === f.name ? f : new File([f], name, { type: f.type });
    });
    toast(named.length === 1 ? `Uploading ${named[0].name}…` : `Uploading ${named.length} files…`);
    try {
      const res = await upload(target, named, () => {});
      // A bare name would resolve to another file of the same name, so use the full path then.
      return res.files.map((w) => {
        const clash = app.tree.some((e) => e.type === "file" && e.path !== w.path && baseName(e.path).toLowerCase() === w.name.toLowerCase());
        return roleCall("embed", clash ? w.path : w.name);
      }).join("\n");
    } catch (e) {
      toast(diskFull(e) ? "The server's disk is full, so the image was not uploaded." : `Not uploaded: ${why(e)}`);
      return "";
    }
  };

  // Text the last visit could not save is saved like any other change.
  const opened = () => {
    setReady(true);
    if (draft && !conflictRef.current) changed();
  };

  const words: Record<Status, string> = { saved: "Saved", unsaved: "Not saved yet", saving: "Saving…", failed: "Not saved" };
  const notice = problem || lease || (cm === null ? "The editor could not be loaded. Reload the page, then try again." : "");
  return (
    <>
      <Bar path={path}>
        {!conflict && <span className="bar-status" role="status">{uploading ? "Uploading…" : words[status]}</span>}
        <button className="btn btn-primary" type="button" onClick={finish}>Done</button>
      </Bar>
      <div className="page">
        <div className="editor">
          {conflict ? (
            <div className="notice is-strong" role="alert">
              <span>
                <b>
                  {!conflict.actor ? "This note changed while you were editing."
                    : conflict.actor === "web" ? "This note was changed in another window."
                    : `${actorName(conflict.actor)} changed this note while you were editing.`}
                </b>{" "}
                Reload their version to see it (your text here is dropped), or keep yours to save it over theirs.
              </span>
              <span className="notice-actions">
                <button className="btn" type="button" aria-expanded={!!compared} onClick={compare}>{compared ? "Hide the differences" : "Show the differences"}</button>
                <button className="btn" type="button" onClick={reloadTheirs}>Reload their version</button>
                <button className="btn" type="button" onClick={keepMine}>Keep yours</button>
              </span>
              {compared && <Diff from={compared.theirs} to={compared.mine} label="From their version to yours" same="Both versions are the same." />}
            </div>
          ) : null}
          {notice ? (
            <div className="notice is-strong" role="alert">
              <span>{notice}</span>
              {!conflict && problem && <span className="notice-actions"><button className="btn" type="button" onClick={() => save()}>Try again</button></span>}
            </div>
          ) : !conflict && <p className="lease">You have this note open for editing. Claude will wait until you are done.</p>}
          {!conflict && <Problems problems={problems} />}
          {cm ? (
            <cm.Editor handle={editor} initial={draft?.text ?? file.text ?? ""} atEnd={fresh} onChange={changed} onSave={save} onFiles={onFiles}
              label="Markdown source" onReady={opened} />
          ) : <div className="editor-host" />}
        </div>
      </div>
    </>
  );
}
