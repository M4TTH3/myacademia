import { useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { PaneContext } from "../app/context.tsx";
import { deleteItem, renameItem } from "../lib/actions.ts";
import { downloadUrl, encodePath, fileUrl, kindOf, parentOf } from "../lib/paths.ts";
import { printPage } from "../lib/print.ts";
import { navigate } from "../lib/router.ts";
import { openIn, usePaneNavigate } from "../lib/tabs.ts";
import { Icon, type IconName } from "./Icon.tsx";

/** The prototype's overflow menu: a <details> that closes on a choice, an outside click or Esc. */
export function Menu({ label, icon = "more", className = "", children }: {
  label: string; icon?: IconName; className?: string; children: ReactNode;
}) {
  const ref = useRef<HTMLDetailsElement>(null);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const close = (e: Event) => {
      const d = ref.current;
      if (d && (e instanceof KeyboardEvent ? e.key === "Escape" : !d.contains(e.target as Node))) d.open = false;
    };
    document.addEventListener("click", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("click", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);
  return (
    <details className={"menu " + className} ref={ref} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="btn icon-btn" aria-label={label} title={label}><Icon name={icon} /></summary>
      <div className="menu-list" onClick={() => { if (ref.current) ref.current.open = false; }}>{children}</div>
    </details>
  );
}

/** A file page's menu. download adds a Download item for pages without their own button. */
export function FileMenu({ path, download = false }: { path: string; download?: boolean }) {
  const go = usePaneNavigate();
  const main = useContext(PaneContext) === "main";
  return (
    <Menu label="More actions">
      {main && <button type="button" className="hide-sm" onClick={() => openIn("side", path)}><Icon name="split" />Open beside</button>}
      <button type="button" onClick={() => navigate("/history/" + encodePath(path))}><Icon name="history" />History</button>
      {kindOf(path) === "markdown" && <button type="button" onClick={printPage}><Icon name="print" />Print</button>}
      {download && <a href={downloadUrl(path)} download><Icon name="download" />Download</a>}
      <button type="button" onClick={() => renameItem(path, false, (to) => go(fileUrl(to), { replace: true }))}>
        <Icon name="edit" />Rename or move
      </button>
      <button type="button" onClick={() => deleteItem(path, false, () => go(fileUrl(parentOf(path))))}>
        <Icon name="trash" />Delete
      </button>
    </Menu>
  );
}
