// The part of a note the reader picked, as in a notebook: a question's title, or one of its boxes. One
// at a time in a window. Claude can ask what it is, so "this" needs no name.

import { useSyncExternalStore } from "react";

export interface Cell {
  path: string;
  question: number;
  box: number; // 0 for the title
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

export const same = (a: Cell | null, b: Cell | null) => a?.path === b?.path && a?.question === b?.question && a?.box === b?.box;

/** Whether c is the one picked. */
export const usePicked = (c: Cell | null) => useSyncExternalStore(onPick, () => c !== null && same(c, picked), () => false);
