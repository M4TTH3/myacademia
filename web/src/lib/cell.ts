// The part of a note the reader picked, as in a notebook: a question's title, or one of its boxes. One
// at a time in a window. Claude can ask what it is, so "this" needs no name.

import { useSyncExternalStore } from "react";

export interface Cell {
  path: string;
  question: number;
  box: number; // 0 for the title
  id: string; // of the question's title, which stays when another question goes in above
}

let picked: Cell | null = null;
const subscribers = new Set<() => void>();

export const pickedCell = () => picked;

export function pick(c: Cell | null) {
  picked = c;
  for (const fn of subscribers) fn();
}

export function onPick(fn: () => void): () => void {
  subscribers.add(fn);
  return () => void subscribers.delete(fn);
}

export const same = (a: Cell | null, b: Cell | null) => a?.path === b?.path && a?.id === b?.id && a?.box === b?.box;

/** After the note at path changed: the picked question by its new number, or none if its title is gone. */
export function followPick(path: string, headings: { id: string; question?: number }[]) {
  if (picked?.path !== path) return;
  const question = headings.find((h) => h.question && h.id === picked!.id)?.question;
  if (!question) pick(null);
  else if (question !== picked.question) pick({ ...picked, question });
}

/** After a file or folder moved. */
export function movePick(move: (path: string) => string) {
  if (picked && move(picked.path) !== picked.path) pick({ ...picked, path: move(picked.path) });
}

/** Whether c is the one picked. */
export const usePicked = (c: Cell | null) => useSyncExternalStore(onPick, () => c !== null && same(c, picked), () => false);
