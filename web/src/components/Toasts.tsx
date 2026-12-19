import { useSyncExternalStore } from "react";

interface Toast { id: number; message: string }
let toasts: Toast[] = [];
let next = 1;
const subs = new Set<() => void>();
const emit = () => subs.forEach((s) => s());

export function toast(message: string) {
  const t = { id: next++, message };
  toasts = [...toasts.slice(-2), t];
  emit();
  setTimeout(() => {
    toasts = toasts.filter((x) => x !== t);
    emit();
  }, 3200);
}

export function Toasts() {
  const list = useSyncExternalStore((fn) => { subs.add(fn); return () => subs.delete(fn); }, () => toasts);
  return (
    <div className="toasts" role="status" aria-live="polite">
      {list.map((t) => <div key={t.id} className="toast">{t.message}</div>)}
    </div>
  );
}
