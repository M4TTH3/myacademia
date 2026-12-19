// A file's saved versions, newest first. Restoring writes a version back as a new change.

import { useCallback, useEffect, useMemo, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { Code } from "../components/Code.tsx";
import { confirmDialog } from "../components/Dialog.tsx";
import { Icon } from "../components/Icon.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, ApiError, actorName, versionUrl, why, type FileData, type Version } from "../lib/api.ts";
import { affects, useVaultEvents } from "../lib/events.ts";
import { baseName, displayName, ext, fileUrl, kindOf } from "../lib/paths.ts";
import { navigate } from "../lib/router.ts";
import { fullTime, relative } from "../lib/time.ts";
import { parse } from "../markdown/parse.ts";
import { Markdown } from "../markdown/render.tsx";

const verbs: Record<string, string> = {
  created: "Created", edited: "Edited", restored: "Restored", moved: "Moved", changed: "Changed", deleted: "Deleted",
};

/**
 * What a version says about this file, in a line. A commit lists every change it holds
 * ("web: edited Fall 2026/CS451/Q&A.md") and only the lines about this path count.
 * A checkpoint's first line is the person's own words.
 */
function summary(v: Version, path: string): string {
  const [first = "", ...rest] = v.message.split("\n").map((l) => l.trim()).filter(Boolean);
  if (!/^sync\b/i.test(first)) return `\u201c${first}\u201d`;
  const said: string[] = [];
  for (const line of rest) {
    const m = /^(.+?): (created|edited|restored|moved|changed|deleted) (?:folder )?(.+)$/.exec(line);
    if (!m) continue;
    const [, actor, verb, what] = m;
    if (what !== path && !what.startsWith(path + " ") && !what.endsWith(" " + path)) continue;
    const phrase = actor === "outside the app" ? `${verbs[verb]} outside the app` : `${verbs[verb]} by ${actor === "web" ? "you" : actorName(actor)}`;
    if (!said.includes(phrase)) said.push(phrase);
  }
  return said.join("; ") || "Saved automatically";
}

export function HistoryView({ path }: { path: string }) {
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [current, setCurrent] = useState<FileData | null | undefined>(undefined);
  const [selected, setSelected] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api.history(path).then(
      (r) => {
        setVersions(r.versions ?? []);
        setSelected((s) => s || r.versions?.[0]?.id || "");
      },
      (e) => setError(e instanceof ApiError && e.status === 404 ? "There is no history for this path." : why(e)),
    );
    api.get(path).then((f) => setCurrent("entries" in f ? null : (f as FileData)), () => setCurrent(null));
  }, [path]);
  useEffect(load, [load]);
  useVaultEvents((e) => {
    if (affects(e, path)) load();
  });

  const version = versions?.find((v) => v.id === selected);
  return (
    <>
      <Bar path={path} here="History" />
      <div className="page">
        <h1 className="page-title">History of {displayName(path)}</h1>
        <p className="page-sub">
          {current === null ? "This file has been deleted or moved. Its saved versions are below." : "Changes are saved here automatically. Pick a version to read it, compare it or restore it."}
        </p>
        {error ? (
          <div className="notice is-strong" role="alert"><span>{error}</span></div>
        ) : !versions ? (
          <div className="loading">Loading the history…</div>
        ) : versions.length === 0 ? (
          <div className="empty-state"><p>Nothing has been saved to the history yet. Changes are saved a few minutes after they are made.</p></div>
        ) : (
          <div className="history">
            <ul className="versions" aria-label="Versions">
              {versions.map((v, i) => (
                <li key={v.id}>
                  <button type="button" className={v.id === selected ? "is-current" : undefined} onClick={() => setSelected(v.id)}
                    aria-current={v.id === selected ? "true" : undefined}>
                    <b>{i === 0 ? "Latest saved" : relative(v.time)}</b>
                    <span>{fullTime(v.time)}</span>
                    <span>{summary(v, path)}</span>
                  </button>
                </li>
              ))}
            </ul>
            {version && <VersionPane key={version.id} path={path} version={version} current={current ?? null} />}
          </div>
        )}
      </div>
    </>
  );
}

function VersionPane({ path, version, current }: { path: string; version: Version; current: FileData | null }) {
  const app = useApp();
  const kind = kindOf(path);
  const textual = kind === "markdown" || kind === "text" || kind === "svg" || kind === "html";
  const [mode, setMode] = useState<"view" | "diff">("view");
  const [text, setText] = useState<string | null>(null);
  const [diff, setDiff] = useState<string | null>(null);
  const [problem, setProblem] = useState("");

  useEffect(() => {
    if (kind === "markdown" || kind === "text") api.versionText(version.id, path).then(setText, (e) => setProblem(why(e)));
  }, [kind, path, version.id]);

  useEffect(() => {
    if (mode !== "diff" || !current) return;
    setDiff(null);
    api.diff(path, version.id).then((r) => setDiff(r.diff), (e) => setProblem(why(e)));
  }, [mode, path, version.id, current?.hash]);

  const restore = async () => {
    const ok = await confirmDialog({
      title: "Restore this version?",
      body: `${displayName(path)} goes back to how it was on ${fullTime(version.time)}. It is saved as a new change, so the history keeps every saved version.`,
      action: "Restore",
    });
    if (!ok) return;
    try {
      await api.restore(path, version.id, current?.hash);
      toast("Restored");
      navigate(fileUrl(path));
    } catch (e) {
      setProblem(why(e));
    }
  };

  const parsed = useMemo(() => (kind === "markdown" && text !== null ? parse(text) : null), [kind, text]);

  let body;
  if (mode === "diff") {
    body = diff === null ? <div className="loading">Comparing…</div>
      : diff === "" ? <p className="muted">This version is the same as the file now.</p>
      : <DiffView diff={diff} />;
  } else if (parsed) {
    body = <div className="prose"><Markdown tokens={parsed.tokens} opts={{ notePath: path, links: app.links, openSource: app.openSource, ancestors: [path] }} /></div>;
  } else if (kind === "text" && text !== null) {
    body = <Code className="text-view" code={text} lang={ext(path)} />;
  } else if (kind === "image" || kind === "svg") {
    body = <div className={kind === "svg" ? "viewer is-svg" : "viewer"}><img src={versionUrl(version.id, path)} alt={baseName(path)} /></div>;
  } else if (kind === "markdown" || kind === "text") {
    body = <div className="loading" />;
  } else {
    body = (
      <p className="muted">
        This version cannot be shown here. <a href={versionUrl(version.id, path)} target="_blank" rel="noopener">Open it</a> or download it.
      </p>
    );
  }

  return (
    <div className="version">
      <div className="version-head">
        <span className="meta">{fullTime(version.time)}</span>
        <span className="notice-actions">
          {textual && current && (
            <span className="seg" role="group" aria-label="Show">
              <button type="button" className={mode === "view" ? "is-on" : undefined} aria-pressed={mode === "view"} onClick={() => setMode("view")}>This version</button>
              <button type="button" className={mode === "diff" ? "is-on" : undefined} aria-pressed={mode === "diff"} onClick={() => setMode("diff")}>Changes since</button>
            </span>
          )}
          <a className="btn icon-btn" href={versionUrl(version.id, path, true)} download aria-label="Download this version" title="Download this version">
            <Icon name="download" />
          </a>
          <button className="btn" type="button" onClick={restore}><Icon name="restore" />Restore</button>
        </span>
      </div>
      {problem && <div className="notice is-strong" role="alert"><span>{problem}</span></div>}
      <div className="version-body">{body}</div>
    </div>
  );
}

/** A unified diff without its file headers. */
function DiffView({ diff }: { diff: string }) {
  const lines = diff.replace(/\n$/, "").split("\n");
  return (
    <pre className="diff" aria-label="Changes from this version to the file now">
      {lines.map((l, i) => {
        if (/^(diff |index |--- |\+\+\+ |new file|deleted file|similarity|rename |Binary )/.test(l)) return null;
        const cls = l.startsWith("@@") ? "hunk" : l.startsWith("+") ? "add" : l.startsWith("-") ? "del" : undefined;
        return <span key={i} className={cls}>{l || " "}</span>;
      })}
    </pre>
  );
}
