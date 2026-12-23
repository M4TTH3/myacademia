// Tokens to React elements. No HTML string is built from a note, so raw HTML in it can only be text.

import type { Token } from "markdown-it";
import { Fragment, memo, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import type { SourceRef } from "../app/context.tsx";
import { Code } from "../components/Code.tsx";
import { Demo } from "../components/Demo.tsx";
import { Diagram } from "../components/Diagram.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { TeX } from "../components/Math.tsx";
import { PdfPage, usePdf } from "../components/Pdf.tsx";
import { Box, Question } from "../components/Question.tsx";
import { Steps, type Step } from "../components/Steps.tsx";
import { api, type CourseLink } from "../lib/api.ts";
import { affects, useVaultEvents } from "../lib/events.ts";
import type { LinkIndex } from "../lib/links.ts";
import { baseName, decode, decodePath, displayName, fileUrl, kindOf, pageOf, rawUrl, slugify } from "../lib/paths.ts";
import { clock } from "../lib/due.ts";
import { tick, useSchedule } from "../lib/schedule.ts";
import { shortDate } from "../lib/time.ts";
import { why } from "../lib/api.ts";
import { toast } from "../components/Toasts.tsx";
import { useApp } from "../app/context.tsx";
import { external, maxDemos, maxShown, resolveRelative, shownIn } from "./budget.ts";
import { parse, section } from "./parse.ts";
import { attrOf, callName, parseInfo, parseList, target, type Call } from "./plugins.ts";
import { attr, meta, type CallMeta, type OldMeta, type TaskInfo } from "./syntax.ts";

export interface RenderOptions {
  notePath: string;
  links: LinkIndex;
  /** Absent where tasks cannot be ticked: embeds and old versions. */
  onTask?: (task: TaskInfo, done: boolean) => void;
  openSource: (ref: SourceRef) => void;
  /** Whether a question's title and boxes can be picked: in a note's own view. */
  cells?: boolean;
  /** Notes being embedded, outermost first, against embedding loops. */
  ancestors: string[];
  /** The note embeds and schedule lists drawn in full, set by Markdown. */
  shown?: Set<Token>;
}

interface Node {
  token: Token;
  children: (Node | Token)[];
}

/** Nests a flat run of tokens by their open and close pairs. */
function nest(tokens: Token[]): (Node | Token)[] {
  const root: Node = { token: null as unknown as Token, children: [] };
  const stack: Node[] = [root];
  for (const t of tokens) {
    if (t.nesting === 1) {
      const n: Node = { token: t, children: [] };
      stack[stack.length - 1].children.push(n);
      stack.push(n);
    } else if (t.nesting === -1) {
      if (stack.length > 1) stack.pop();
    } else {
      stack[stack.length - 1].children.push(t);
    }
  }
  return root.children;
}

const isNode = (x: Node | Token): x is Node => "token" in x;

/** A block's first source line, for finding your place again. Notes embedded in this one have none. */
const lineOf = (t: Token, o: RenderOptions) => (t.map && o.ancestors.length === 1 ? t.map[0] + 1 : undefined);

export const Markdown = memo(function Markdown({ tokens, opts }: { tokens: Token[]; opts: RenderOptions }) {
  const tree = useMemo(() => nest(tokens), [tokens]);
  const o = useMemo(() => ({ ...opts, shown: shownIn(tokens, opts.links, opts.notePath) }), [tokens, opts]);
  return <>{blocks(tree, o)}</>;
});

function blocks(nodes: (Node | Token)[], o: RenderOptions, taskText = false): ReactNode[] {
  return nodes.map((n, i) => (isNode(n) ? blockNode(n, o, i, taskText && i === 0) : blockLeaf(n, o, i)));
}

function blockLeaf(t: Token, o: RenderOptions, key: number): ReactNode {
  switch (t.type) {
    case "inline":
      return <Fragment key={key}>{inlines(t.children ?? [], o)}</Fragment>;
    case "fence":
    case "code_block":
      return <Code key={key} code={t.content.replace(/\n$/, "")} lang={t.info} line={lineOf(t, o)} />;
    case "call_fence":
      return <CallFence key={key} c={meta<CallMeta>(t)} source={t.content} line={lineOf(t, o)} shown={!!o.shown?.has(t)} o={o} />;
    case "old_block":
    case "old_fence": {
      const m = meta<OldMeta>(t);
      return (
        <Problem key={key} message={m.message} line={lineOf(t, o)}>
          {t.content && <pre><code>{t.content.replace(/\n$/, "")}</code></pre>}
        </Problem>
      );
    }
    case "hr":
      return <hr key={key} data-line={lineOf(t, o)} />;
    default:
      return null; // front matter, and anything unknown
  }
}

function align(t: Token): string | undefined {
  const s = attr(t, "style");
  if (s.includes("right")) return "ta-right";
  if (s.includes("center")) return "ta-center";
  return undefined;
}

const containers = new Set(["callout", "schedule", "question", "box", "steps", "step"]);

const isStep = (n: Node | Token): n is Node => isNode(n) && n.token.type === "call_open" && meta<CallMeta>(n.token).call.name === "step";

/** A block's title and what is under it. An empty block with no title has no children. */
function titled(n: Node): [Node | null, (Node | Token)[]] {
  const [first, ...rest] = n.children;
  return first !== undefined && isNode(first) && first.token.type === "call_title_open" ? [first, rest] : [null, n.children];
}

function stepOf(n: Node, o: RenderOptions): Step {
  const [title, body] = titled(n);
  const { call, problem } = meta<CallMeta>(n.token);
  const why = call.err || problem;
  return {
    title: title ? blocks(title.children, o) : "No title",
    line: lineOf(n.token, o),
    body: <>{why && <Problem message={why} />}{blocks(body, o)}</>,
  };
}

/** What follows "Source:" in a paragraph that starts with it, else null. */
function sourceOf(n: Node | Token | undefined): Token[] | null {
  if (!n || !isNode(n) || n.token.type !== "paragraph_open") return null;
  const [first, ...rest] = (n.children[0] as Token).children ?? [];
  if (first?.type !== "text" || !/^source:/i.test(first.content)) return null;
  return [{ ...first, content: first.content.replace(/^source:\s*/i, "") } as Token, ...rest];
}

function blockNode(n: Node, o: RenderOptions, key: number, taskText: boolean): ReactNode {
  const t = n.token;
  const kids = () => blocks(n.children, o);
  const line = lineOf(t, o);
  switch (t.type) {
    case "paragraph_open": {
      const inline = n.children.find((c) => !isNode(c) && c.type === "inline") as Token | undefined;
      const content = inline ? inlines(inline.children ?? [], o) : null;
      const cls = taskText ? "task-text" : attr(t, "class") || undefined;
      if (t.hidden) return <span key={key} className={cls}>{content}</span>;
      // A paragraph holding a slide, a note or a web page cannot be a <p>.
      return hasBlockEmbed(inline, o)
        ? <div key={key} className={cls ? "para " + cls : "para"} data-line={line}>{content}</div>
        : <p key={key} className={cls} data-line={line}>{content}</p>;
    }
    case "heading_open": {
      const H = t.tag as "h1";
      return <H key={key} id={attr(t, "id") || undefined} data-line={line}>{kids()}</H>;
    }
    case "blockquote_open":
      return <blockquote key={key} data-line={line}>{kids()}</blockquote>;
    case "call_open": {
      const { call, problem, question, box, asked = "" } = meta<CallMeta>(t);
      const [head, rest] = titled(n);
      const title = head && blocks(head.children, o);
      const body = blocks(rest, o);
      const note = problem && <Problem message={problem} />;
      const err = call.err || (!containers.has(call.name) ? `{${callName(call)}} has no view here` : "");
      if (err) {
        return (
          <Problem key={key} message={err} line={line}>
            {title && <div className="callout-title">{title}</div>}
            {body}
          </Problem>
        );
      }
      const cell = o.cells && question ? { path: o.notePath, question, box: box ?? 0, id: asked } : null;
      if (call.name === "question") {
        const source = sourceOf(rest[0]);
        return (
          <Question key={key} n={question ?? 0} id={attr(t, "id")} cell={cell} line={line} title={title} source={source && inlines(source, o)}>
            {note}{source ? body.slice(1) : body}
          </Question>
        );
      }
      if (call.name === "box") return <Box key={key} cell={cell} line={line}>{note}{body}</Box>;
      if (call.name === "steps") {
        const shared = blocks(rest.filter((c) => !isStep(c)), o);
        return <Steps key={key} line={line} shared={<>{note}{shared}</>} steps={rest.filter(isStep).map((c) => stepOf(c, o))} />;
      }
      if (call.name === "schedule") {
        return <CourseBlock key={key} code={attrOf(call, "code")} title={title} line={line}>{note}{body}</CourseBlock>;
      }
      const fold = attrOf(call, "fold");
      if (fold) {
        return (
          <details key={key} className={"callout callout-" + call.command} open={fold === "open"} data-line={line}>
            <summary className="callout-title">{title ?? call.command.charAt(0).toUpperCase() + call.command.slice(1)}</summary>
            {note}{body}
          </details>
        );
      }
      return (
        <div key={key} className={"callout callout-" + call.command} data-line={line}>
          {title && <div className="callout-title">{title}</div>}
          {note}{body}
        </div>
      );
    }
    case "bullet_list_open":
      return <ul key={key} data-line={line}>{kids()}</ul>;
    case "ordered_list_open": {
      const start = Number(attr(t, "start") || 1);
      return <ol key={key} start={start !== 1 ? start : undefined} data-line={line}>{kids()}</ol>;
    }
    case "list_item_open": {
      const task = t.meta?.task as TaskInfo | undefined;
      if (!task) return <li key={key} data-line={line}>{kids()}</li>;
      return (
        <li key={key} className={task.checked ? "task is-done" : "task"} data-line={line}>
          <button type="button" className="task-tick" disabled={!o.onTask}
            aria-label={task.checked ? "Mark as not done" : "Mark as done"} aria-pressed={task.checked}
            onClick={() => o.onTask?.(task, !task.checked)}>
            <Icon name="check" />
          </button>
          <div className="task-body">{blocks(n.children, o, true)}</div>
        </li>
      );
    }
    case "table_open":
      return <div key={key} className="table-wrap" data-line={line}><table>{kids()}</table></div>;
    case "thead_open":
      return <thead key={key}>{kids()}</thead>;
    case "tbody_open":
      return <tbody key={key}>{kids()}</tbody>;
    case "tr_open":
      return <tr key={key} data-line={line}>{kids()}</tr>;
    case "th_open":
      return <th key={key} className={align(t)}>{kids()}</th>;
    case "td_open":
      return <td key={key} className={align(t)}>{kids()}</td>;
    default:
      return <Fragment key={key}>{kids()}</Fragment>;
  }
}

function inlines(tokens: Token[], o: RenderOptions): ReactNode[] {
  return inlineNodes(nest(tokens), o);
}

function inlineNodes(nodes: (Node | Token)[], o: RenderOptions): ReactNode[] {
  return nodes.map((n, i) => {
    if (isNode(n)) {
      const kids = inlineNodes(n.children, o);
      switch (n.token.type) {
        case "em_open": return <em key={i}>{kids}</em>;
        case "strong_open": return <strong key={i}>{kids}</strong>;
        case "s_open": return <del key={i}>{kids}</del>;
        case "link_open": return <MdLink key={i} href={attr(n.token, "href")} o={o}>{kids}</MdLink>;
        default: return <Fragment key={i}>{kids}</Fragment>;
      }
    }
    switch (n.type) {
      case "text": return n.content;
      case "softbreak":
      case "hardbreak": return <br key={i} />;
      case "code_inline": return <code key={i}>{n.content}</code>;
      case "call": return <InlineCall key={i} call={meta<CallMeta>(n).call} source={n.content} o={o} shown={!!o.shown?.has(n)} />;
      case "old": return <Bad key={i} text={n.content} message={meta<OldMeta>(n).message} />;
      case "image": return <MdImage key={i} src={attr(n, "src")} alt={n.content} o={o} shown={!!o.shown?.has(n)} />;
      default: return n.content || null;
    }
  });
}

/** The page id a heading fragment links to. */
const headingHash = (fragment: string) => (fragment ? slugify(fragment) : "");

function MdLink({ href, o, children }: { href: string; o: RenderOptions; children: ReactNode }) {
  if (external(href)) {
    if (/^mailto:/i.test(href)) return <a href={href}>{children}</a>;
    return <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>;
  }
  if (href.startsWith("#")) return <a href={"#" + slugify(decode(href.slice(1)))}>{children}</a>;
  const { path, fragment } = resolveRelative(href, o.links, o.notePath);
  if (!path) return <span className="is-unresolved" title="No file at this link">{children}</span>;
  return <VaultLink path={path} fragment={fragment} o={o}>{children}</VaultLink>;
}

/** PDFs open beside the note, the rest navigate. */
function VaultLink({ path, fragment, o, children }: { path: string; fragment: string; o: RenderOptions; children: ReactNode }) {
  if (kindOf(path) === "pdf") {
    const page = pageOf(fragment);
    return (
      <a href={fileUrl(path, page > 1 ? "page=" + page : "")}
        onClick={(e) => {
          if (e.metaKey || e.ctrlKey || e.shiftKey) return;
          e.preventDefault();
          o.openSource({ path, page });
        }}>
        {children}
      </a>
    );
  }
  return <a href={fileUrl(path, headingHash(fragment))}>{children}</a>;
}

/** A problem the syntax check found, drawn where it is with what to write instead. */
function Problem({ message, line, children }: { message: string; line?: number; children?: ReactNode }) {
  return (
    <div className="syntax-problem" data-line={line}>
      <p className="syntax-problem-msg" role="note"><Icon name="alert" />{message}</p>
      {children}
    </div>
  );
}

/** Inline source the check refused, kept as written and marked. */
function Bad({ text, message }: { text: string; message: string }) {
  return <code className="syntax-bad" title={message}>{text}</code>;
}

const dateWords: Record<string, string> = { due: "Due", start: "Starts", done: "Done" };

function InlineCall({ call, source, o, shown }: { call: Call; source: string; o: RenderOptions; shown: boolean }) {
  if (call.err) return <Bad text={source} message={call.err} />;
  switch (call.name) {
    case "math":
      return <TeX tex={call.body} display={call.command === "display"} />;
    case "link":
      return <CallLink body={call.body} o={o} />;
    case "embed": {
      const t = target(call.body);
      const width = Number(attrOf(call, "width")) || undefined;
      const height = Number(attrOf(call, "height")) || undefined;
      return <Embed target={t.path} fragment={t.fragment} alt={t.text} width={width} height={height} o={o} shown={shown} />;
    }
    case "demo":
      return <DemoCall body={call.body} o={o} shown={shown} />;
    case "due":
    case "start":
    case "done":
      return <span className="task-date" title={source}>{dateWords[call.name]} {shortDate(call.body)}</span>;
    case "time":
      return <span className="task-date" title={source}>{clock(call.body)}</span>;
    case "weight":
      return <span className="weight-tag" title={source}>{call.body.trim()}</span>;
    default:
      return <Bad text={source} message={`{${callName(call)}} has no view here`} />;
  }
}

/** A demo runs in the note that holds it, and a note embedding that one links to it. */
function DemoCall({ body, o, shown }: { body: string; o: RenderOptions; shown: boolean }) {
  const t = target(body);
  const path = o.links.resolve(t.path, o.notePath);
  const name = t.text || displayName(path || t.path);
  if (!path) return <span className="is-unresolved" title={`No file named “${t.path}” yet`}>{name}</span>;
  if (o.ancestors.length > 1) return <a href={fileUrl(o.notePath)}>{name}</a>;
  if (!shown) return <span className="faint">Only {maxDemos} demos run in one note.</span>;
  return <Demo path={path} title={name} />;
}

function CallLink({ body, o }: { body: string; o: RenderOptions }) {
  const t = target(body);
  const text = t.text || (t.fragment && t.path ? `${t.path} > ${t.fragment}` : t.path || t.fragment);
  if (!t.path) return <a href={"#" + slugify(t.fragment)}>{text}</a>;
  const path = o.links.resolve(t.path, o.notePath);
  if (!path) return <span className="is-unresolved" title={`No file named “${t.path}” yet`}>{text}</span>;
  return <VaultLink path={path} fragment={t.fragment} o={o}>{text}</VaultLink>;
}

function CallFence({ c, source, line, shown, o }: { c: CallMeta; source: string; line?: number; shown: boolean; o: RenderOptions }) {
  const { call } = c;
  const err = call.err || (!["math", "schedule", "diagram"].includes(call.name) ? `{${callName(call)}} has no view here` : "");
  if (err) {
    return (
      <Problem message={err} line={line}>
        <pre><code>{source.replace(/\n$/, "")}</code></pre>
      </Problem>
    );
  }
  if (call.name === "math") return <TeX tex={call.body} display line={line} />;
  if (call.name === "diagram") return <Diagram body={call.body} label={call.arg} line={line} />;
  if (call.command === "info") {
    const { info } = parseInfo(call.body);
    return (
      <div className="course-info" data-line={line}>
        {info.links.length > 0 && <p className="course-links"><CourseLinks links={info.links.map((l) => ({ text: l.text, target: l.target, vault: !l.web }))} o={o} /></p>}
        {info.weights.length > 0 && <Weights weights={info.weights.map((w) => ({ item: w.row, weight: w.share }))} />}
      </div>
    );
  }
  if (!shown) return <p className="faint" data-line={line}>Only {maxShown} schedule lists are shown in one note.</p>;
  return <ScheduleList body={call.body} line={line} />;
}

/** A :::{schedule:course} block, in its course's colour. */
function CourseBlock({ code, title, line, children }: { code: string; title: ReactNode; line?: number; children: ReactNode }) {
  const { codeClass } = useApp();
  return (
    <section className={"course-block " + codeClass(code)} data-line={line}>
      <div className="course-block-head">
        <span className="dot" />
        <span className="course-code">{code}</span>
        {title && <span className="course-title">{title}</span>}
      </div>
      {children}
    </section>
  );
}

/** A course's links: web addresses open in a new tab, and notes and files in the vault here. */
export function CourseLinks({ links, o }: { links: CourseLink[]; o: RenderOptions }) {
  return links.map((l, n) => {
    if (!l.vault) {
      return /^https?:/i.test(l.target)
        ? <a key={n} href={l.target} target="_blank" rel="noopener noreferrer">{l.text}</a>
        : <span key={n} className="faint">{l.text}</span>;
    }
    const t = target(l.target);
    const path = o.links.resolve(t.path, o.notePath);
    return path
      ? <VaultLink key={n} path={path} fragment={t.fragment} o={o}>{l.text}</VaultLink>
      : <span key={n} className="faint" title={`No file named “${t.path}” yet`}>{l.text}</span>;
  });
}

/** A course's grade weight rows. */
export function Weights({ weights }: { weights: { item: string; weight: string }[] }) {
  return (
    <dl className="weights">
      {weights.map((w, n) => (
        <Fragment key={n}><dt>{w.item}</dt><dd className="num">{w.weight}</dd></Fragment>
      ))}
    </dl>
  );
}

/** A schedule:list block: the deadlines it asks for, ticked like on the dashboard. */
function ScheduleList({ body, line }: { body: string; line?: number }) {
  const sched = useSchedule();
  const { courseClass } = useApp();
  const { list } = parseList(body);
  const items = (sched?.items ?? []).filter((i) =>
    (!list.term || i.term.toLowerCase() === list.term.toLowerCase()) &&
    (!list.course || i.course.toLowerCase() === list.course.toLowerCase()) &&
    (list.status === "all" || (list.status === "done") === i.done) &&
    (!(list.from || list.to) || (!!i.due && (!list.from || i.due >= list.from) && (!list.to || i.due <= list.to))),
  ).slice(0, list.limit || 100);
  return (
    <ul className="list tasks schedule-list" data-line={line}>
      {!sched && <li><span className="none">Loading the schedule…</span></li>}
      {sched && items.length === 0 && <li><span className="none">Nothing matches.</span></li>}
      {items.map((i) => (
        <li key={i.id} className={courseClass(i.term + "/" + i.course) + (i.done ? " is-done" : "")}>
          <button className="tick" type="button" aria-label={(i.done ? "Mark as not done: " : "Mark as done: ") + i.title}
            aria-pressed={i.done} onClick={() => tick(i, !i.done).catch((e) => toast(why(e)))}>
            <Icon name="check" />
          </button>
          <span className="t" title={i.title}><b>{i.course}</b>{i.title}</span>
          <span className="when">
            <span className="d num">{i.due ? shortDate(i.due) : "No date"}{i.time && ", " + clock(i.time)}</span>
          </span>
        </li>
      ))}
    </ul>
  );
}

function MdImage({ src, alt, o, shown }: { src: string; alt: string; o: RenderOptions; shown: boolean }) {
  if (external(src)) {
    // img-src allows this site only, and the vault should not phone home: link instead.
    return <a href={src} target="_blank" rel="noopener noreferrer" className="file-chip"><Icon name="image" />{alt || "Image on the web"}</a>;
  }
  const { path, fragment } = resolveRelative(src, o.links, o.notePath);
  return <Embed target={path || decodePath(src)} fragment={fragment} alt={alt} resolved={path} o={o} shown={shown} />;
}

/** Whether a paragraph holds an embed drawn as a block: a slide, a note or a web page. */
function hasBlockEmbed(inline: Token | undefined, o: RenderOptions): boolean {
  return (inline?.children ?? []).some((c) => {
    if (c.type !== "call") return false;
    const { call } = meta<CallMeta>(c);
    if (call.err || call.name !== "embed") return false;
    const k = kindOf(o.links.resolve(target(call.body).path, o.notePath));
    return k === "pdf" || k === "markdown" || k === "html";
  });
}

interface EmbedProps {
  target: string;
  fragment: string;
  alt: string;
  width?: number;
  height?: number;
  resolved?: string;
  o: RenderOptions;
  /** Whether a note is drawn in full, rather than as a link. */
  shown: boolean;
}

function Embed({ target: name, fragment, alt: altText, width, height, resolved, o, shown }: EmbedProps) {
  const path = resolved ?? o.links.resolve(name, o.notePath);
  if (!path) {
    return <span className="is-unresolved" title={`No file named “${name}” yet`}>{altText || name}</span>;
  }
  const alt = altText || displayName(path);
  switch (kindOf(path)) {
    case "image":
    case "svg":
      // SVG in an <img> never runs scripts, and the raw route sandboxes it too.
      return <img className={kindOf(path) === "svg" ? "is-svg" : undefined} src={rawUrl(path)} alt={alt} width={width} height={height} loading="lazy" />;
    case "pdf":
      return <SlideEmbed path={path} page={pageOf(fragment)} width={width} o={o} />;
    case "markdown":
      // One level deep, so the notes a page draws stay few.
      if (!shown || o.ancestors.includes(path) || o.ancestors.length >= 2) {
        return <a href={fileUrl(path)}>{displayName(path)}</a>;
      }
      return <NoteEmbed key={path} path={path} fragment={fragment} o={o} />;
    case "html":
      return (
        <>
          <iframe className="html-embed" src={rawUrl(path)} sandbox="" title={displayName(path)} loading="lazy" />
          <a className="faint small" href={fileUrl(path)}>Open {baseName(path)}</a>
        </>
      );
    default:
      return (
        <a className="file-chip" href={fileUrl(path)}>
          <Icon name={kindIcon(kindOf(path))} />{baseName(path)}
        </a>
      );
  }
}

function SlideEmbed({ path, page, width, o }: { path: string; page: number; width?: number; o: RenderOptions }) {
  const [version, setVersion] = useState(0);
  useVaultEvents((e) => {
    if (affects(e, path)) setVersion((v) => v + 1);
  });
  const { doc, error } = usePdf(path, version);
  const open = () => o.openSource({ path, page });
  const label = `Open ${baseName(path)} at page ${page}`;
  return (
    <span className="slide-embed" role="button" tabIndex={0} aria-label={label} title={label}
      style={width ? { maxWidth: width } : undefined}
      onClick={open}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          open();
        }
      }}>
      <PdfPage doc={doc} n={page} error={error} />
    </span>
  );
}

function NoteEmbed({ path, fragment, o }: { path: string; fragment: string; o: RenderOptions }) {
  const [text, setText] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const load = useCallback(() => {
    api.get(path).then(
      (f) => {
        setText("text" in f && typeof f.text === "string" ? f.text : "");
        setFailed(false);
      },
      () => setFailed(true),
    );
  }, [path]);
  useEffect(load, [load]);
  useVaultEvents((e) => {
    if (affects(e, path)) load();
  });
  const tokens = useMemo(() => (text === null ? [] : section(parse(text).tokens, fragment)), [text, fragment]);
  if (failed) return <span className="is-unresolved">{displayName(path)}</span>;
  const heading = headingHash(fragment);
  return (
    <div className="note-embed">
      <a className="note-embed-head" href={fileUrl(path, heading)}><Icon name="file" />{displayName(path)}{heading ? ` > ${fragment}` : ""}</a>
      <div className="prose">
        {text === null ? <p className="faint">Loading…</p> : (
          <Markdown tokens={tokens} opts={{ ...o, notePath: path, onTask: undefined, cells: false, ancestors: [...o.ancestors, path] }} />
        )}
      </div>
    </div>
  );
}
