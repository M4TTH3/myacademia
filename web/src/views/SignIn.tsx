// The password lives only in this form's state and the request that sends it. Cleared after every attempt.

import { useEffect, useRef, useState, type SubmitEvent } from "react";
import { api, ApiError } from "../lib/api.ts";
import { seconds } from "../lib/time.ts";

export function SignIn({ onSignedIn }: { onSignedIn: (username: string, csrf: string) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [wait, setWait] = useState(0);
  const passwordRef = useRef<HTMLInputElement>(null);

  // Count down a rate limit, then let the person try again.
  useEffect(() => {
    if (wait <= 0) return;
    const t = setTimeout(() => setWait((w) => w - 1), 1000);
    return () => clearTimeout(t);
  }, [wait]);

  const submit = async (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (busy || wait > 0) return;
    setBusy(true);
    setProblem("");
    try {
      const r = await api.signIn(username, password);
      setPassword("");
      onSignedIn(r.username, r.csrfToken);
    } catch (err) {
      setPassword("");
      if (err instanceof ApiError && err.status === 429) {
        setWait(Math.max(1, Number(err.body.retryAfterSeconds) || 60));
      } else if (err instanceof ApiError && err.status === 401) {
        setProblem("The username or password is wrong.");
      } else {
        setProblem("The server could not be reached. Check your connection and try again.");
      }
      setBusy(false);
      passwordRef.current?.focus();
    }
  };

  return (
    <div className="signin">
      <form className="signin-box" onSubmit={submit}>
        <div className="brand"><span className="brand-mark" aria-hidden="true">m</span>MyAcademia</div>
        <h1>Sign in</h1>
        {wait > 0 ? (
          <div className="notice is-strong" role="alert"><span>Too many attempts. Try again in {seconds(wait)}.</span></div>
        ) : problem ? (
          <div className="notice is-strong" role="alert"><span>{problem}</span></div>
        ) : null}
        <label htmlFor="signin-user">Username</label>
        <input id="signin-user" className="field" type="text" name="username" autoComplete="username" autoCapitalize="none"
          spellCheck={false} required autoFocus value={username} onChange={(e) => setUsername(e.target.value)} />
        <label htmlFor="signin-password">Password</label>
        <input id="signin-password" ref={passwordRef} className="field" type="password" name="password" autoComplete="current-password"
          required value={password} onChange={(e) => setPassword(e.target.value)} />
        <button className="btn btn-primary" type="submit" disabled={busy || wait > 0}>{busy ? "Signing in…" : "Sign in"}</button>
      </form>
    </div>
  );
}
