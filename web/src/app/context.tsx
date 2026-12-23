import { createContext, useContext } from "react";
import type { PageTop } from "../components/Pdf.tsx";
import type { Entry } from "../lib/api.ts";
import type { LinkIndex } from "../lib/links.ts";
import type { Pane } from "../lib/workspace.ts";

export interface SourceRef {
  path: string;
  page: number;
  at?: PageTop; // opens it exactly here, on the way back
}

export interface AppState {
  username: string;
  tree: Entry[]; // without hidden paths
  treeLoaded: boolean;
  folders: Set<string>;
  links: LinkIndex;
  /** The course colour class (c1 to c6) for a path inside a course folder, or "". */
  courseClass: (path: string) => string;
  /** The colour class for a course code, such as CS451, or "". */
  codeClass: (code: string) => string;
  openSource: (ref: SourceRef) => void;
  openPalette: () => void;
  openShortcuts: () => void;
  toggleSidebar: () => void;
  signOut: () => void;
}

export const AppContext = createContext<AppState | null>(null);

export function useApp(): AppState {
  const a = useContext(AppContext);
  if (!a) throw new Error("useApp outside the app");
  return a;
}

/** The element pages scroll in, the sheet or the source panel, for lazy drawing. */
export const ScrollRoot = createContext<HTMLElement | null>(null);

/** Which pane of a split view a page is in. */
export const PaneContext = createContext<Pane>("main");
