// The keyboard shortcuts, in a dialog opened from the sidebar or with ?.

import { useEffect, useRef } from "react";

const mac = /Mac|iPhone|iPad/.test(navigator.userAgent);
const mod = mac ? "⌘" : "Ctrl";
const alt = mac ? "⌥" : "Alt";

type Row = [keys: string[], what: string];

const groups: [string, Row[]][] = [
  ["Anywhere", [
    [[mod, "K"], "Search notes and files"],
    [["?"], "Show these shortcuts"],
    [[mod, "P"], "Print the note"],
    [["Esc"], "Close search, the source panel or the sidebar"],
  ]],
  ["Tabs", [
    [[alt, "."], "Next tab"],
    [[alt, ","], "Previous tab"],
    [[alt, "P"], "Keep the file as a tab, or close its tab"],
    [[alt, "\\"], "Split the view, or close the split"],
  ]],
  ["Search", [
    [["↑", "↓"], "Move through the results"],
    [["Enter"], "Open the result"],
  ]],
  ["Editing a note", [
    [[mod, "S"], "Save"],
    [[mod, "F"], "Find in the note"],
    [[mod, "Z"], "Undo"],
    [mac ? [mod, "⇧", "Z"] : [mod, "Y"], "Redo"],
    [["Tab"], "Indent the line"],
  ]],
];

export function Shortcuts({ onClose }: { onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current!;
    d.showModal();
    return () => {
      if (d.open) d.close();
    };
  }, []);
  return (
    <dialog ref={ref} className="dlg shortcuts" aria-labelledby="shortcuts-title" onClose={onClose}>
      <h2 id="shortcuts-title">Keyboard shortcuts</h2>
      {groups.map(([name, rows]) => (
        <section key={name}>
          <h3>{name}</h3>
          <dl>
            {rows.map(([keys, what]) => (
              <div key={what}>
                <dt>{keys.map((k) => <kbd key={k}>{k}</kbd>)}</dt>
                <dd>{what}</dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
      <div className="dlg-actions">
        {/* Closing it first puts focus back where it was. */}
        <button type="button" className="btn" onClick={() => ref.current?.close()} autoFocus>Done</button>
      </div>
    </dialog>
  );
}
