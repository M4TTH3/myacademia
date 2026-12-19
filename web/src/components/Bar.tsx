// The sticky bar at the top of the sheet: sidebar switch, where you are, and the page's actions.

import type { ReactNode } from "react";
import { useApp } from "../app/context.tsx";
import { displayName, fileUrl } from "../lib/paths.ts";
import { Icon } from "./Icon.tsx";

/** trail replaces the folders of path, for pages that are not files. */
export function Bar({ path, here, trail, children }: {
  path?: string; here?: string; trail?: { label: string; href: string }[]; children?: ReactNode;
}) {
  const { toggleSidebar, courseClass } = useApp();
  const segs = path ? path.split("/") : [];
  const crumbs = trail ?? segs.slice(0, -1).map((label, i) => ({ label, href: fileUrl(segs.slice(0, i + 1).join("/")) }));
  // On a phone only one folder fits: the course, or else the nearest folder. A trail shows none there.
  const keep = trail ? -1 : crumbs.length > 1 && courseClass(path ?? "") ? 1 : crumbs.length - 1;
  return (
    <header className="bar">
      <button className="btn icon-btn side-toggle" type="button" aria-label="Show or hide the sidebar" onClick={toggleSidebar}>
        <Icon name="panel" />
      </button>
      <nav className="crumbs" aria-label="Where you are">
        {crumbs.map((c, i) => (
          <span key={c.href} className={i === keep ? "crumb" : "crumb hide-sm"}>
            <a href={c.href}>{c.label}</a><span className="sep"> / </span>
          </span>
        ))}
        <span className="here" aria-current="page">{here ?? (path ? displayName(path) : path === "" ? "Files" : "")}</span>
      </nav>
      {children && <div className="bar-actions">{children}</div>}
    </header>
  );
}
