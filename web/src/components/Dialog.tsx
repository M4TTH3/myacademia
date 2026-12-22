// Questions that need an answer, one native <dialog> at a time. It traps focus and closes on Esc.

import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode, type SubmitEvent } from "react";

interface Base {
  title: string;
  body?: ReactNode;
  action: string; // the button's words: what happens
}

interface ConfirmReq extends Base {
  kind: "confirm";
  resolve: (ok: boolean) => void;
}

interface PromptReq extends Base {
  kind: "prompt";
  label: string;
  value?: string;
  /** The part selected at first, [from, to]: for a rename, the name without its extension. */
  select?: [number, number];
  /** An empty value is an answer. */
  optional?: boolean;
  /** Returns an error to show and keep the dialog open, or nothing to close it. */
  submit: (value: string) => Promise<string | void> | string | void;
  resolve: (value: string | null) => void;
}

type Req = ConfirmReq | PromptReq;

let current: Req | null = null;
const subs = new Set<() => void>();
const set = (r: Req | null) => {
  current = r;
  for (const s of subs) s();
};

export function confirmDialog(o: Base): Promise<boolean> {
  return new Promise((resolve) => set({ ...o, kind: "confirm", resolve }));
}

export function promptDialog(o: Omit<PromptReq, "kind" | "resolve">): Promise<string | null> {
  return new Promise((resolve) => set({ ...o, kind: "prompt", resolve }));
}

export function DialogHost() {
  const req = useSyncExternalStore(
    (fn) => {
      subs.add(fn);
      return () => subs.delete(fn);
    },
    () => current,
  );
  if (!req) return null;
  return <DialogView key={req.title + req.action} req={req} />;
}

function DialogView({ req }: { req: Req }) {
  const ref = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [value, setValue] = useState(req.kind === "prompt" ? req.value ?? "" : "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const done = useRef(false);

  const finish = (result: boolean | string | null) => {
    if (done.current) return;
    done.current = true;
    // Closing it before it goes puts focus back where it was.
    if (ref.current?.open) ref.current.close();
    if (req.kind === "confirm") req.resolve(result === true);
    else req.resolve(typeof result === "string" ? result : null);
    set(null);
  };

  useEffect(() => {
    const d = ref.current!;
    d.showModal();
    if (req.kind === "prompt" && input.current) {
      input.current.focus();
      input.current.setSelectionRange(...(req.select ?? [0, input.current.value.length]));
    }
    return () => {
      if (d.open) d.close();
    };
  }, [req]);

  const onSubmit = async (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (req.kind === "confirm") return finish(true);
    const v = value.trim();
    if (!v && !(req.kind === "prompt" && req.optional)) return setError("This cannot be empty.");
    setBusy(true);
    try {
      const err = await req.submit(v);
      if (err) {
        setError(err);
        setBusy(false);
        return;
      }
    } catch (x) {
      setError(x instanceof Error ? x.message : "That did not work.");
      setBusy(false);
      return;
    }
    finish(v);
  };

  return (
    <dialog ref={ref} className="dlg" onClose={() => finish(null)} onCancel={() => finish(null)}>
      <form method="dialog" onSubmit={onSubmit}>
        <h2>{req.title}</h2>
        {req.body && <p>{req.body}</p>}
        {req.kind === "prompt" && (
          <>
            <label htmlFor="dlg-input">{req.label}</label>
            <input id="dlg-input" ref={input} className="field" value={value} autoComplete="off" spellCheck={false}
              onChange={(e) => { setValue(e.target.value); setError(""); }} />
            {error && <p className="dlg-error" role="alert">{error}</p>}
          </>
        )}
        <div className="dlg-actions">
          <button type="button" className="btn btn-quiet" onClick={() => finish(null)}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={busy}>{req.action}</button>
        </div>
      </form>
    </dialog>
  );
}
