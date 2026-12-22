// The quick switcher (Ctrl/Cmd-K): sessions and file names first, then full-text matches with a snippet.

import { useEffect, useRef, useState } from "react";
import { api, type SearchResult } from "../lib/api.ts";
import { displayName, fileUrl, parentOf } from "../lib/paths.ts";
import { navigate } from "../lib/router.ts";
import { sessionUrl, useSessions } from "../lib/sessions.ts";

interface Item { path: string; url: string; title: string; at?: string; snippet?: string; group: "name" | "session" | "text" }

function where(p: string): string {
  return parentOf(p).split("/").filter(Boolean).slice(-2).join(" / ");
}

/** The fragment that opens a file where it matched. */
const hashOf = (r: SearchResult) => (r.page ? "page=" + r.page : r.line && r.line > 1 ? "L" + r.line : "");

export function Palette({ onClose }: { onClose: () => void }) {
  const [q, setQ] = useState("");
  const [items, setItems] = useState<Item[] | null>(null);
  const [sel, setSel] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const seq = useRef(0);
  const waiting = useRef(true); // items are not for the text in the field yet
  const enter = useRef(false); // Enter came first
  const state = useSessions();
  const sessions = useRef(state);
  sessions.current = state;

  useEffect(() => input.current?.focus(), []);

  useEffect(() => {
    const query = q.trim();
    const id = ++seq.current;
    waiting.current = true;
    enter.current = false;
    if (!query) {
      setItems(null);
      return;
    }
    const t = setTimeout(async () => {
      const [names, texts] = await Promise.all([
        api.search(query, "name", 8).catch(() => ({ results: [] as SearchResult[] })),
        api.search(query, "text", 12).catch(() => ({ results: [] as SearchResult[] })),
      ]);
      if (id !== seq.current) return; // a newer query is on its way
      const seen = new Set(names.results.map((r) => r.path));
      const lower = query.toLowerCase();
      const found = (sessions.current?.sessions ?? []).filter((s) => s.title.toLowerCase().includes(lower)).slice(0, 4);
      const next = [
        ...found.map((s): Item => ({ path: s.folder, url: sessionUrl(s.id), title: s.title, group: "session" })),
        ...names.results.map((r): Item => ({ path: r.path, url: fileUrl(r.path), title: displayName(r.path), group: "name" })),
        ...texts.results.filter((r) => !seen.has(r.path)).map((r): Item => ({
          path: r.path, url: fileUrl(r.path, hashOf(r)), title: r.title || displayName(r.path),
          at: r.page ? `, page ${r.page}` : "", snippet: r.snippet, group: "text",
        })),
      ];
      waiting.current = false;
      if (enter.current && next.length) return open(next[0]);
      setItems(next);
      setSel(0);
    }, 120);
    return () => {
      clearTimeout(t);
      seq.current++; // closed: an Enter still waiting is off
    };
  }, [q]);

  useEffect(() => {
    list.current?.querySelector(".is-selected")?.scrollIntoView({ block: "nearest" });
  }, [sel]);

  const open = (it: Item) => {
    onClose();
    navigate(it.url);
  };

  const onKey = (e: React.KeyboardEvent) => {
    const n = items?.length ?? 0;
    if (e.key === "ArrowDown" && n) { e.preventDefault(); setSel((s) => (s + 1) % n); }
    else if (e.key === "ArrowUp" && n) { e.preventDefault(); setSel((s) => (s - 1 + n) % n); }
    else if (e.key === "Enter") {
      e.preventDefault();
      if (waiting.current) enter.current = !!q.trim();
      else if (items?.[sel]) open(items[sel]);
    }
    else if (e.key === "Escape") { e.preventDefault(); onClose(); }
  };

  let firstText = -1;
  return (
    <div className="palette" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="palette-box" role="dialog" aria-modal="true" aria-label="Search">
        <input ref={input} type="text" placeholder="Search notes, files and sessions" autoComplete="off" spellCheck={false}
          value={q} onChange={(e) => setQ(e.target.value)} onKeyDown={onKey}
          role="combobox" aria-expanded={!!items?.length} aria-controls="palette-list" aria-activedescendant={items?.length ? `pal-${sel}` : undefined} />
        {items !== null && (
          <ul id="palette-list" ref={list} role="listbox">
            {items.length === 0 && <li className="none">No matches. Try a file name or a phrase from a note.</li>}
            {items.map((it, i) => {
              const heading = it.group === "text" && firstText < 0 && i > 0 ? (firstText = i, <li key="g" className="group" role="presentation">In notes and slides</li>) : null;
              return [heading,
                <li key={it.group + it.path} role="option" id={`pal-${i}`} aria-selected={i === sel}>
                  <a href={it.url} className={(it.group === "text" ? "hit" : "") + (i === sel ? " is-selected" : "")}
                    onMouseMove={() => setSel(i)}
                    onClick={(e) => { e.preventDefault(); open(it); }}>
                    {it.group === "text" ? (
                      <>
                        <span className="t">{it.title}</span>
                        <span className="loc">{where(it.path)}{it.at}</span>
                        {it.snippet && <span className="snip">{it.snippet}</span>}
                      </>
                    ) : (
                      <>{it.title}<span>{it.group === "session" ? "Session" : where(it.path)}</span></>
                    )}
                  </a>
                </li>];
            })}
          </ul>
        )}
      </div>
    </div>
  );
}
