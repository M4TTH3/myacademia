// The plain-source editor (CodeMirror 6), loaded on first use. It gives back exactly what was typed:
// CRLF is kept when the whole file uses it, nothing is trimmed or reformatted.
// It lives in a shadow root: in the document CodeMirror adds a <style> element, which style-src 'self'
// blocks, while in a shadow root it uses a constructed stylesheet, which the CSP allows.

import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { search, searchKeymap } from "@codemirror/search";
import { EditorState } from "@codemirror/state";
import { drawSelection, EditorView, highlightSpecialChars, keymap } from "@codemirror/view";
import { useEffect, useRef, type RefObject } from "react";

export interface EditorHandle {
  /** The text, joined with the file's own line endings. */
  value(): string;
  reset(text: string): void;
  /** Resolves once pasted or dropped files are uploaded and their embeds inserted. */
  settled(): Promise<unknown>;
  /** The line, from 1, at height y on the screen. */
  lineAt(y: number): number;
  /** Where line n starts on the screen. */
  lineTop(n: number): number;
}

interface Props {
  /** Filled in once the editor exists, and kept after it unmounts so the last text can still be saved. */
  handle: RefObject<EditorHandle | null>;
  initial: string;
  /** Start with the cursor at the end, for a new note. */
  atEnd?: boolean;
  onChange: () => void;
  onSave: () => void;
  /** Uploads pasted or dropped files and resolves to the text to insert. */
  onFiles: (files: File[]) => Promise<string>;
  label: string;
  /** Called once handle is filled in. */
  onReady?: () => void;
}

// Its look is set here, not in app.css, because of the shadow root. The colour variables still reach it.
const look = EditorView.theme({
  "&": { backgroundColor: "transparent", color: "var(--ink)", fontSize: "var(--editor-size, .875rem)" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "var(--mono)", lineHeight: "1.7", overflow: "visible" },
  ".cm-content": { padding: "0 0 30vh", caretColor: "var(--ink)", minHeight: "70vh" },
  ".cm-line": { padding: "0" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--ink)" },
  ".cm-selectionBackground": { background: "color-mix(in srgb, var(--ink) 18%, transparent) !important" },
  ".cm-specialChar": { color: "var(--ink-3)" },
  // The search panel sits under the page's bar, which is 3rem high.
  ".cm-panels": { backgroundColor: "var(--paper)", color: "var(--ink)", zIndex: "5" },
  ".cm-panels.cm-panels-top": { top: "3rem", borderBottom: "1px solid var(--line)" },
  ".cm-panel.cm-search": { padding: ".6rem 2rem .6rem 0", fontFamily: "var(--sans)", fontSize: ".8125rem" },
  ".cm-textfield, .cm-button": {
    background: "var(--paper)", color: "var(--ink)", border: "1px solid var(--line)", borderRadius: "6px", padding: ".2rem .5rem", fontSize: ".8125rem",
  },
  ".cm-panel.cm-search [name=close]": { fontSize: "1.1rem", color: "var(--ink-2)" },
  ".cm-panel.cm-search label, .cm-panel.cm-search [name=select]": { display: "none" },
  ".cm-searchMatch": { backgroundColor: "color-mix(in srgb, oklch(80% .15 85) 45%, transparent)" },
  ".cm-searchMatch-selected": { backgroundColor: "color-mix(in srgb, oklch(75% .17 60) 65%, transparent)" },
});

/** "\r\n" only when every line ends so. A stray "\r" otherwise stays a character. */
function separator(text: string): string {
  const crlf = (text.match(/\r\n/g) ?? []).length;
  const lf = (text.match(/\n/g) ?? []).length;
  return crlf > 0 && crlf === lf ? "\r\n" : "\n";
}

function insertAt(v: EditorView, text: string, at: number) {
  const pos = Math.min(at, v.state.doc.length);
  v.dispatch({ changes: { from: pos, insert: text }, selection: { anchor: pos + text.length }, scrollIntoView: true });
  v.focus();
}

export function Editor({ handle, initial, atEnd, onChange, onSave, onFiles, label, onReady }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const props = useRef({ onChange, onSave, onFiles });
  props.current = { onChange, onSave, onFiles };

  // Made once. Later text comes in through reset().
  useEffect(() => {
    let destroyed = false;
    const uploads = new Set<Promise<void>>();
    const upload = (e: Event, v: EditorView, list: FileList | null | undefined, at: number) => {
      const files = [...(list ?? [])];
      if (!files.length) return false;
      e.preventDefault();
      const p: Promise<void> = props.current.onFiles(files)
        .then((t) => { if (t && !destroyed) insertAt(v, t, at); })
        .finally(() => uploads.delete(p));
      uploads.add(p);
      return true;
    };
    const state = (text: string) => EditorState.create({
      doc: text,
      extensions: [
        EditorState.lineSeparator.of(separator(text)),
        history(),
        drawSelection(),
        search({ top: true }), // the browser's own finds only the lines on screen
        EditorState.phrases.of({ next: "Next", previous: "Previous", replace: "Replace", "replace all": "Replace all" }),
        highlightSpecialChars(),
        look,
        EditorView.lineWrapping,
        EditorView.contentAttributes.of({ "aria-label": label, spellcheck: "true", autocapitalize: "sentences" }),
        keymap.of([
          { key: "Mod-s", preventDefault: true, run: () => { props.current.onSave(); return true; } },
          ...searchKeymap,
          ...defaultKeymap,
          ...historyKeymap,
          indentWithTab,
        ]),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) props.current.onChange();
        }),
        EditorView.domEventHandlers({
          paste: (e, v) => upload(e, v, e.clipboardData?.files, v.state.selection.main.head),
          drop: (e, v) => upload(e, v, e.dataTransfer?.files, v.posAtCoords({ x: e.clientX, y: e.clientY }) ?? v.state.selection.main.head),
        }),
      ],
    });
    const el = host.current!;
    const shadow = el.shadowRoot ?? el.attachShadow({ mode: "open" });
    const v = new EditorView({ state: state(initial), parent: shadow, root: shadow });
    if (atEnd) v.dispatch({ selection: { anchor: v.state.doc.length } });
    v.focus();
    handle.current = {
      value: () => v.state.sliceDoc(),
      reset: (text) => v.setState(state(text)),
      settled: () => Promise.all(uploads),
      lineAt: (y) => v.state.doc.lineAt(v.lineBlockAtHeight(y - v.documentTop).from).number,
      lineTop: (n) => v.documentTop + v.lineBlockAt(v.state.doc.line(Math.min(Math.max(1, n), v.state.doc.lines)).from).top,
    };
    onReady?.();
    return () => {
      destroyed = true;
      v.destroy();
    };
  }, []);

  return <div className="editor-host" ref={host} />;
}
