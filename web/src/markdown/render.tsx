// Tokens to React elements. No HTML string is built from a note, so raw HTML in it can only be text.

import type { Token } from "markdown-it";
import { Fragment, memo, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import type { SourceRef } from "../app/context.tsx";
import { Code } from "../components/Code.tsx";
import { Icon, kindIcon } from "../components/Icon.tsx";
import { TeX } from "../components/Math.tsx";
import { PdfPage, usePdf } from "../components/Pdf.tsx";
import { api } from "../lib/api.ts";
import { affects, useVaultEvents } from "../lib/events.ts";
import type { LinkIndex } from "../lib/links.ts";
import { baseName, decode, decodePath, displayName, fileUrl, kindOf, pageOf, rawUrl, slugify } from "../lib/paths.ts";
import { shortDate } from "../lib/time.ts";
import { attr, meta, type CalloutInfo, type TaskInfo, type WikiLink } from "./obsidian.ts";
import { parse, section } from "./parse.ts";

export interface RenderOptions {
  notePath: string;
  links: LinkIndex;
  /** Absent where tasks cannot be ticked: embeds and old versions. */
  onTask?: (task: TaskInfo, done: boolean) => void;
  openSource: (ref: SourceRef) => void;
  /** Notes being embedded, outermost first, against embedding loops. */
  ancestors: string[];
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
  return <>{blocks(tree, opts)}</>;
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
    case "math_display":
      return <TeX key={key} tex={t.content} display line={lineOf(t, o)} />;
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
    case "callout_open": {
      const c = meta<CalloutInfo>(t);
      const [title, ...body] = n.children;
      const titleContent = isNode(title) ? blocks(title.children, o) : null;
      if (c.fold) {
        return (
          <details key={key} className={"callout callout-" + c.kind} open={c.fold === "+"} data-line={line}>
            <summary className="callout-title">{titleContent}</summary>
            {blocks(body, o)}
          </details>
        );
      }
      return (
        <div key={key} className={"callout callout-" + c.kind} data-line={line}>
          <div className="callout-title">{titleContent}</div>
          {blocks(body, o)}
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
      case "math_inline": return <TeX key={i} tex={n.content} display={false} />;
      case "math_inline_display": return <TeX key={i} tex={n.content} display />;
      case "wikilink": return <WikiLinkView key={i} link={meta<WikiLink>(n)} o={o} />;
      case "image": return <MdImage key={i} src={attr(n, "src")} alt={n.content} o={o} />;
      case "task_date": {
        const d = meta<{ kind: "due" | "done"; date: string }>(n);
        return (
          <span key={i} className="task-date" title={n.content}>
            {d.kind === "due" ? "Due" : "Done"} {shortDate(d.date)}
          </span>
        );
      }
      default: return n.content || null;
    }
  });
}

const external = (href: string) => /^[a-z][a-z0-9+.-]*:/i.test(href);

/** The page id a heading fragment links to. Block ids (^abc) are not anchors here. */
const headingHash = (fragment: string) => (fragment && !fragment.startsWith("^") ? slugify(fragment) : "");

/** A markdown link's path: next to the note first, then by name like a wikilink. */
function resolveRelative(href: string, o: RenderOptions): { path: string; fragment: string } {
  const hash = href.indexOf("#");
  const fragment = hash < 0 ? "" : decodePath(href.slice(hash + 1));
  const target = decodePath(hash < 0 ? href : href.slice(0, hash));
  if (!target) return { path: "", fragment };
  const rel = target.startsWith("./") || target.startsWith("../") ? target : "./" + target;
  return { path: o.links.resolve(rel, o.notePath) || o.links.resolve(target, o.notePath), fragment };
}

function MdLink({ href, o, children }: { href: string; o: RenderOptions; children: ReactNode }) {
  if (external(href)) {
    if (/^mailto:/i.test(href)) return <a href={href}>{children}</a>;
    return <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>;
  }
  if (href.startsWith("#")) return <a href={"#" + slugify(decode(href.slice(1)))}>{children}</a>;
  const { path, fragment } = resolveRelative(href, o);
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

function WikiLinkView({ link, o }: { link: WikiLink; o: RenderOptions }) {
  if (link.embed) return <Embed link={link} o={o} />;
  const text = link.alias || (link.fragment && link.target ? `${link.target} > ${link.fragment}` : link.target || link.fragment);
  if (!link.target) return <a href={"#" + slugify(link.fragment)}>{text}</a>;
  const path = o.links.resolve(link.target, o.notePath);
  if (!path) return <span className="is-unresolved" title={`No file named “${link.target}” yet`}>{text}</span>;
  return <VaultLink path={path} fragment={link.fragment} o={o}>{text}</VaultLink>;
}

function MdImage({ src, alt, o }: { src: string; alt: string; o: RenderOptions }) {
  if (external(src)) {
    // img-src allows this site only, and the vault should not phone home: link instead.
    return <a href={src} target="_blank" rel="noopener noreferrer" className="file-chip"><Icon name="image" />{alt || "Image on the web"}</a>;
  }
  const { path, fragment } = resolveRelative(src, o);
  return <Embed link={{ target: path || decodePath(src), fragment, alias: alt, embed: true }} resolved={path} o={o} />;
}

/** Whether a paragraph holds an embed drawn as a block: a slide, a note or a web page. */
function hasBlockEmbed(inline: Token | undefined, o: RenderOptions): boolean {
  return (inline?.children ?? []).some((c) => {
    if (c.type !== "wikilink" || !meta<WikiLink>(c).embed) return false;
    const k = kindOf(o.links.resolve(meta<WikiLink>(c).target, o.notePath));
    return k === "pdf" || k === "markdown" || k === "html";
  });
}

/** "400" or "400x300" from an embed's alias. */
function size(alias: string): { width?: number; height?: number } {
  const m = /^(\d+)(?:x(\d+))?$/.exec(alias.trim());
  return m ? { width: Number(m[1]), height: m[2] ? Number(m[2]) : undefined } : {};
}

function Embed({ link, o, resolved }: { link: WikiLink; o: RenderOptions; resolved?: string }) {
  const path = resolved ?? o.links.resolve(link.target, o.notePath);
  if (!path) {
    return <span className="is-unresolved" title={`No file named “${link.target}” yet`}>{link.target}</span>;
  }
  const { width, height } = size(link.alias);
  const alt = width ? displayName(path) : link.alias || displayName(path);
  switch (kindOf(path)) {
    case "image":
    case "svg":
      // SVG in an <img> never runs scripts, and the raw route sandboxes it too.
      return <img className={kindOf(path) === "svg" ? "is-svg" : undefined} src={rawUrl(path)} alt={alt} width={width} height={height} loading="lazy" />;
    case "pdf":
      return <SlideEmbed path={path} page={pageOf(link.fragment)} width={width} o={o} />;
    case "markdown":
      if (o.ancestors.includes(path) || o.ancestors.length >= 3) {
        return <a href={fileUrl(path)}>{displayName(path)}</a>;
      }
      return <NoteEmbed key={path} path={path} fragment={link.fragment} o={o} />;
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
          <Markdown tokens={tokens} opts={{ ...o, notePath: path, onTask: undefined, ancestors: [...o.ancestors, path] }} />
        )}
      </div>
    </div>
  );
}
