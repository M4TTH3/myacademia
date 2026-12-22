// /skills and /skills/<name>: the skills Claude loads before it works in the vault. Each is a folder in
// Skills with a SKILL.md, read here and edited with the note editor.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { confirmDialog, promptDialog } from "../components/Dialog.tsx";
import { Icon } from "../components/Icon.tsx";
import { toast } from "../components/Toasts.tsx";
import { requestEdit, takeEditRequest } from "../lib/actions.ts";
import { api, ApiError, actorName, why, type FileData, type Skill } from "../lib/api.ts";
import type { Draft } from "../lib/drafts.ts";
import { affects, useVaultEvents } from "../lib/events.ts";
import { navigate } from "../lib/router.ts";
import { parse } from "../markdown/parse.ts";
import { Markdown, type RenderOptions } from "../markdown/render.tsx";
import { DraftNotice, EditNote, useUnsaved } from "./Note.tsx";

const skillPath = (name: string) => `Skills/${name}/SKILL.md`;
const skillUrl = (name: string) => `/skills/${encodeURIComponent(name)}`;
const nameRule = /^[a-z0-9]+(-[a-z0-9]+)*$/;

export function SkillsView({ name }: { name: string }) {
  const [skills, setSkills] = useState<Skill[] | null>(null);
  const [problem, setProblem] = useState("");

  const loadList = useCallback(() => {
    api.skills().then((r) => {
      setSkills(r.skills ?? []);
      setProblem("");
    }, (e) => setProblem(why(e)));
  }, []);
  useEffect(loadList, [loadList]);

  // With none chosen, show the first.
  useEffect(() => {
    if (!name && skills && skills.length > 0) navigate(skillUrl(skills[0].name), { replace: true });
  }, [name, skills]);

  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  useVaultEvents((e) => {
    const inSkills = (p?: string) => !!p && (p === "Skills" || p.startsWith("Skills/"));
    if (e.type === "change" && !inSkills(e.change.path) && !inSkills(e.change.to)) return;
    clearTimeout(timer.current);
    timer.current = setTimeout(loadList, 250);
  });

  const current = skills?.find((s) => s.name === name);
  return (
    <SkillPage key={name} name={name} skills={skills} current={current} listProblem={problem} />
  );
}

function SkillPage({ name, skills, current, listProblem }: {
  name: string; skills: Skill[] | null; current?: Skill; listProblem: string;
}) {
  const path = skillPath(name);
  const [file, setFile] = useState<FileData | null>(null);
  const [missing, setMissing] = useState(false);
  const [editing, setEditing] = useState(false);
  const [fresh, setFresh] = useState(false);
  const [refused, setRefused] = useState("");
  const unsaved = useUnsaved(path, file?.text);
  const [draft, setDraft] = useState<Draft | null>(null);

  const load = useCallback(() => {
    if (!name) return;
    api.get(path).then(
      (d) => {
        setFile(d as FileData);
        setMissing(false);
      },
      (e) => {
        setFile(null);
        setMissing(e instanceof ApiError && e.status === 404);
      },
    );
  }, [name, path]);
  useEffect(load, [load]);

  useVaultEvents((e) => {
    if (editing) return;
    if (affects(e, path)) load();
  });

  const edit = useCallback(async (from: Draft | null, isNew = false) => {
    setRefused("");
    try {
      await api.lease(path);
      setDraft(from);
      setFresh(isNew);
      setEditing(true);
    } catch (e) {
      setRefused(e instanceof ApiError && e.code === "busy"
        ? `${actorName(String(e.body.holder))} is editing this skill. You can edit it when they are done.`
        : why(e));
    }
  }, [path]);

  // A skill just made here opens in the editor.
  useEffect(() => {
    if (file && takeEditRequest(path)) edit(unsaved, true);
  }, [file, path, edit]);

  if (editing && file) {
    return <EditNote file={file} fresh={fresh} draft={draft} done={() => { setEditing(false); load(); }} />;
  }

  return (
    <>
      <Bar here="Skills">
        {file && <button className="btn" type="button" onClick={() => edit(unsaved)}>Edit</button>}
        <button className="btn" type="button" onClick={createSkill}><Icon name="plus" />New skill</button>
      </Bar>
      <div className="page">
        <h1 className="page-title">Skills</h1>
        <p className="page-sub">Instructions Claude loads before it works in your vault. Edit them to change how it writes.</p>
        {listProblem && <div className="notice is-strong" role="alert"><span>{listProblem}</span></div>}
        {skills && skills.length === 0 ? (
          <p className="muted skills-empty">No skills yet. A skill is a folder in Skills with a SKILL.md in it.</p>
        ) : (
          <div className="skills">
            <ul className="skill-list">
              {(skills ?? []).map((s) => (
                <li key={s.name}>
                  <a href={skillUrl(s.name)} className={s.name === name ? "is-current" : undefined} aria-current={s.name === name ? "page" : undefined}>
                    <b>{s.name}</b>
                    <span>{s.problem ? "Not loaded by Claude" : (s.builtIn ? "Built in. " : "") + s.description}</span>
                  </a>
                </li>
              ))}
            </ul>
            <article className="prose">
              {current?.problem && (
                <div className="notice is-strong" role="status">
                  <span><b>Claude does not load this skill.</b> {current.problem}</span>
                </div>
              )}
              {current?.builtIn && (
                <div className="notice">
                  <span>Built in. You can edit it, but it cannot be deleted or saved empty.</span>
                  <button className="btn" type="button" onClick={() => reset(name, load)}>Reset to default</button>
                </div>
              )}
              {file && unsaved && <DraftNotice path={path} draft={unsaved} open={() => edit(unsaved)} />}
              {refused && <div className="notice is-strong" role="alert"><span>{refused}</span></div>}
              {file ? <SkillText file={file} /> : missing ? <p className="muted">This skill has no SKILL.md.</p> : name ? <div className="loading" /> : null}
            </article>
          </div>
        )}
      </div>
    </>
  );
}

function SkillText({ file }: { file: FileData }) {
  const app = useApp();
  const parsed = useMemo(() => parse(file.text ?? ""), [file.text]);
  // Tasks are not ticked here: a skill is instructions, not a list.
  const opts = useMemo<RenderOptions>(
    () => ({ notePath: file.path, links: app.links, openSource: app.openSource, ancestors: [file.path] }),
    [file.path, app.links, app.openSource],
  );
  return <Markdown tokens={parsed.tokens} opts={opts} />;
}

async function reset(name: string, after: () => void) {
  const ok = await confirmDialog({
    title: `Reset ${name} to its default?`,
    body: "Its text goes back to what came with myacademia. Your version stays in the skill's history.",
    action: "Reset",
  });
  if (!ok) return;
  try {
    await api.resetSkill(name);
    toast(`Reset ${name}`);
    after();
  } catch (e) {
    toast(why(e));
  }
}

async function createSkill() {
  let created = "";
  await promptDialog({
    title: "New skill",
    label: "Name, such as exam-prep",
    action: "Create skill",
    submit: async (v) => {
      const n = v.trim();
      if (!nameRule.test(n) || n.length > 64) return "Use lower-case letters, digits and single hyphens, such as exam-prep.";
      if (n === "anthropic-skills") return "That name is reserved by Claude.";
      const text = `---\nname: ${n}\ndescription: Say what this skill does and when Claude should use it.\n---\n\n# ${n}\n\n`;
      try {
        await api.write(skillPath(n), text);
        created = n;
      } catch (e) {
        return why(e);
      }
    },
  });
  if (!created) return;
  requestEdit(skillPath(created));
  navigate(skillUrl(created));
}
