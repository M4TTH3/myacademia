// A learning session: its recap, and the files it touched under the names the session gives them.
// The files never move. The names are only shown here.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { promptDialog } from "../components/Dialog.tsx";
import { Icon } from "../components/Icon.tsx";
import { Menu } from "../components/Menu.tsx";
import { toast } from "../components/Toasts.tsx";
import { requestEdit } from "../lib/actions.ts";
import { api, ApiError, why, type FileData, type SessionDetail, type SessionFile } from "../lib/api.ts";
import { onVaultEvent } from "../lib/events.ts";
import { baseName, displayName, fileUrl, parentOf } from "../lib/paths.ts";
import { navigate } from "../lib/router.ts";
import { reloadSessions, sessionSummary, sessionUrl, useSessions } from "../lib/sessions.ts";
import { enterSession, useWs } from "../lib/tabs.ts";
import { relative } from "../lib/time.ts";
import { parse } from "../markdown/parse.ts";
import { Markdown, type RenderOptions } from "../markdown/render.tsx";

const longDay = new Intl.DateTimeFormat(undefined, { month: "long", day: "numeric" });
const longDayYear = new Intl.DateTimeFormat(undefined, { month: "long", day: "numeric", year: "numeric" });

function day(iso: string): string {
  const t = new Date(iso);
  return (t.getFullYear() === new Date().getFullYear() ? longDay : longDayYear).format(t);
}

// "20 minutes ago" and "yesterday" read mid-sentence. A date keeps its capital.
function since(iso: string): string {
  const r = relative(iso);
  return /ago$|^Just now$|^Yesterday$/.test(r) ? r.toLowerCase() : r;
}

/** /sessions: every session, most recent first. */
export function SessionsView() {
  const { codeClass } = useApp();
  const state = useSessions();
  return (
    <>
      <Bar here="Sessions" />
      <div className="page">
        <h1 className="page-title">Sessions</h1>
        <p className="page-sub">Each keeps a short recap of what you learned in a conversation with Claude, and the files it used.</p>
        {state && state.sessions.length === 0 && (
          <div className="empty-state">
            <p>No sessions yet. When you start a run of questions with Claude, ask it to open a session. It keeps the recap here.</p>
          </div>
        )}
        {state && state.sessions.length > 0 && (
          <ul className="list">
            {state.sessions.map((s) => (
              <li key={s.id}>
                <a className="row" href={sessionUrl(s.id)}>
                  <Icon name="chat" />
                  <span className="what">
                    <b>{s.title}</b>
                    <span className={s.course ? codeClass(s.course) : undefined}>
                      {s.course && <span className="dot" />}
                      {s.course ? `${s.course}, ${sessionSummary(s).toLowerCase()}` : sessionSummary(s)}
                    </span>
                  </span>
                  <span className="when">{relative(s.lastActive)}</span>
                </a>
              </li>
            ))}
          </ul>
        )}
      </div>
    </>
  );
}

export function SessionView({ id }: { id: string }) {
  const app = useApp();
  const state = useSessions();
  const inside = useWs((s) => s.session === id);
  const [detail, setDetail] = useState<SessionDetail | null>(null);
  const [recap, setRecap] = useState<FileData | null>(null);
  const [error, setError] = useState(0);
  const seq = useRef(0);

  const load = useCallback(async () => {
    const n = ++seq.current;
    try {
      const d = await api.session(id);
      const r = await api.get(d.recap).then((f) => f as FileData, () => null);
      if (n !== seq.current) return;
      setDetail(d);
      setRecap(r);
      setError(0);
    } catch (e) {
      if (n === seq.current) setError(e instanceof ApiError ? e.status : 1);
    }
  }, [id]);
  useEffect(() => {
    load();
  }, [load]);

  // Follow the session when its folder is renamed. Reload on changes inside it, and on moves and
  // deletes anywhere, which can take its files away.
  useEffect(() => {
    const folder = "Sessions/" + id;
    let t: ReturnType<typeof setTimeout> | undefined;
    const stop = onVaultEvent((e) => {
      if (e.type === "change") {
        const c = e.change;
        if (c.op === "move" && c.folder && c.path === folder && c.to && parentOf(c.to) === "Sessions") {
          navigate(sessionUrl(baseName(c.to)), { replace: true });
          return;
        }
        const inside = c.path.startsWith(folder + "/") || !!c.to?.startsWith(folder + "/");
        if (!inside && c.op !== "move" && c.op !== "delete" && c.op !== "restore") return;
      }
      clearTimeout(t);
      t = setTimeout(load, 300);
    });
    return () => {
      clearTimeout(t);
      stop();
    };
  }, [id, load]);

  // The recap without its first heading, which is the session's title.
  const tokens = useMemo(() => {
    const ts = parse(recap?.text ?? "").tokens;
    if (ts[0]?.type === "heading_open" && ts[0].tag === "h1") ts.splice(0, 3);
    // "Source:" lines read as the prototype's small source links.
    ts.forEach((t, i) => {
      if (t.type === "paragraph_open" && /^source:/i.test(ts[i + 1]?.content ?? "")) t.attrSet("class", "src");
    });
    return ts;
  }, [recap?.text]);

  const opts = useMemo<RenderOptions | null>(() => detail && ({
    notePath: detail.recap, links: app.links, openSource: app.openSource, ancestors: [detail.recap],
  }), [detail, app.links, app.openSource]);

  if (error) {
    return (
      <>
        <Bar here="Session" trail={[{ label: "Sessions", href: "/sessions" }]} />
        <div className="page">
          <div className="page-error">
            {error === 404 ? (
              <>
                <h1>No session here</h1>
                <p>It may have been renamed or deleted.</p>
              </>
            ) : (
              <>
                <h1>This session could not be opened</h1>
                <p>Check your connection and reload the page.</p>
              </>
            )}
            <p><a href="/sessions">See every session</a></p>
          </div>
        </div>
      </>
    );
  }
  if (!detail || !opts) {
    return <><Bar here="Session" trail={[{ label: "Sessions", href: "/sessions" }]} /><div className="page"><div className="loading" /></div></>;
  }

  // The way down from the top session, for the crumbs.
  const byId = new Map((state?.sessions ?? []).map((s) => [s.id, s]));
  const trail = [{ label: "Sessions", href: "/sessions" }];
  const up: { label: string; href: string }[] = [];
  for (let p = byId.get(detail.parent), n = 0; p && n < 20; p = byId.get(p.parent), n++) {
    up.unshift({ label: p.title, href: sessionUrl(p.id) });
  }
  const attached = state?.current === detail.id;
  const cls = detail.course ? app.codeClass(detail.course) : "";

  const copyPrompt = () => {
    const text = `Resume the session "${detail.title}".`;
    navigator.clipboard?.writeText(text).then(() => toast("Copied. Paste it into a new conversation with Claude."),
      () => toast(text));
  };

  const editRecap = async () => {
    try {
      if (!recap) await api.write(detail.recap, `# ${detail.title}\n\n`);
      requestEdit(detail.recap);
      navigate(fileUrl(detail.recap));
    } catch (e) {
      toast(why(e));
    }
  };

  const attach = async (on: boolean) => {
    try {
      await api.attachSession(on ? detail.id : "");
      reloadSessions();
      toast(on ? "Your edits here are now recorded in this session." : "Your edits are no longer recorded in a session.");
    } catch (e) {
      toast(why(e));
    }
  };

  const meta = [
    detail.course ? `${detail.course}.` : "",
    `Started ${day(detail.started)}, last active ${since(detail.lastActive)}.`,
    sessionSummary(detail) + ".",
    detail.status === "open" ? "" : "Closed.",
  ].filter(Boolean).join(" ");

  return (
    <>
      <Bar here={detail.title} trail={[...trail, ...up]}>
        <button className={inside ? "btn" : "btn btn-primary"} type="button" onClick={() => enterSession(inside ? "" : detail.id)}
          title={inside ? "Go back to your usual tabs" : "Switch to this session's own tabs, and record your edits in it"}>
          {inside ? "Leave session" : "Enter session"}
        </button>
        <button className="btn" type="button" onClick={copyPrompt} title="Copy a prompt that resumes this session">
          <Icon name="copy" /><span className="hide-sm">Copy resume prompt</span>
        </button>
        <button className="btn" type="button" onClick={editRecap}>Edit recap</button>
        <Menu label="More actions">
          <button type="button" onClick={() => attach(!attached)}>
            <Icon name="edit" />{attached ? "Stop recording my edits" : "Record my edits here"}
          </button>
          <a href={fileUrl(detail.folder)}><Icon name="folder" />Open its folder</a>
        </Menu>
      </Bar>
      <div className="page">
        <div className={"read " + cls}>
          <header className="read-head prose">
            <h1>{detail.title}</h1>
            <p className="session-meta">{detail.course && <span className="dot" />}{meta}</p>
          </header>
          {(attached || detail.problem) && (
            <div className="read-top">
              {attached && (
                <p className="lease">
                  Your edits in the web app are recorded in this session.{" "}
                  <button className="btn btn-quiet" type="button" onClick={() => attach(false)}>Stop</button>
                </p>
              )}
              {detail.problem && <div className="notice is-strong" role="alert"><span>{detail.problem}</span></div>}
            </div>
          )}
          <article className="prose recap">
            {tokens.length > 0 ? <Markdown tokens={tokens} opts={opts} />
              : <p className="faint">{recap ? "Nothing kept yet. Claude adds to the recap as you go." : "The recap note is missing."}</p>}
          </article>
          {detail.files.length > 0 && <Files detail={detail} onChange={setDetail} />}
        </div>
      </div>
    </>
  );
}

interface Group {
  name: string;
  files: { file: SessionFile; name: string }[];
}

// Alias folders in the order the session first used them, then plain files, then the session's own.
function group(d: SessionDetail): Group[] {
  const groups = new Map<string, Group>();
  const add = (g: string, file: SessionFile, name: string) => {
    const list = groups.get(g) ?? { name: g, files: [] };
    list.files.push({ file, name });
    groups.set(g, list);
  };
  const plain: SessionFile[] = [];
  for (const f of d.files) {
    const cut = f.alias.lastIndexOf("/");
    if (f.alias) add(cut > 0 ? f.alias.slice(0, cut) : "Files", f, f.alias.slice(cut + 1));
    else plain.push(f);
  }
  for (const f of plain) add(f.path.startsWith(d.folder + "/") ? "Working material" : "Files", f, displayName(f.path));
  const order = (g: Group) => (g.name === "Working material" ? 2 : g.name === "Files" ? 1 : 0);
  return [...groups.values()].sort((a, b) => order(a) - order(b));
}

function Files({ detail, onChange }: { detail: SessionDetail; onChange: (d: SessionDetail) => void }) {
  const rename = async (f: SessionFile) => {
    await promptDialog({
      title: "Name in this session",
      body: "Only this session shows the name. The file keeps its own name and place. Use / for a folder, such as Decks/Graphs deck. Leave it empty to show the file's own name.",
      label: "Name",
      value: f.alias,
      optional: true,
      action: "Save",
      submit: async (v) => {
        try {
          onChange(await api.setAliases(detail.id, [{ path: f.path, alias: v }]));
        } catch (e) {
          return why(e);
        }
      },
    });
  };
  return (
    <details className="rail files fold" open>
      <summary>Files in this session</summary>
      {group(detail).map((g) => (
        <div key={g.name}>
          <h3>{g.name}</h3>
          <ul className="aliases">
            {g.files.map(({ file: f, name }) => (
              <li key={f.path} className={f.exists ? undefined : "is-gone"}>
                {f.exists ? (
                  <a className="alias" href={fileUrl(f.path)} title={f.path}>
                    <span className="alias-name">{name}</span><span className="alias-path">{f.path}</span>
                  </a>
                ) : (
                  <span className="alias" title="No longer in the vault">
                    <span className="alias-name">{name}</span><span className="alias-path">{f.path}, no longer there</span>
                  </span>
                )}
                <span className="chip">{f.touch}</span>
                <button className="btn icon-btn alias-edit" type="button" onClick={() => rename(f)}
                  aria-label={`Rename ${name} in this session`} title="Rename in this session">
                  <Icon name="edit" />
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </details>
  );
}
