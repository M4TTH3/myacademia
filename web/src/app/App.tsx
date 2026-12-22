import { useCallback, useEffect, useState } from "react";
import { api, ApiError, onUnauthorized, setCsrf } from "../lib/api.ts";
import { connectEvents, disconnectEvents } from "../lib/events.ts";
import { SignIn } from "../views/SignIn.tsx";
import { Shell } from "./Shell.tsx";

type Auth = { state: "loading" } | { state: "unreachable" } | { state: "out" } | { state: "in"; username: string };

export function App() {
  const [auth, setAuth] = useState<Auth>({ state: "loading" });

  const signedIn = useCallback((username: string, csrf: string) => {
    setCsrf(csrf);
    setAuth({ state: "in", username });
  }, []);
  const signedOut = useCallback(() => {
    setCsrf("");
    setAuth({ state: "out" });
  }, []);

  const check = useCallback(() => {
    api.me().then((me) => signedIn(me.username, me.csrfToken ?? ""), (e) => {
      if (e instanceof ApiError && e.status === 401) signedOut();
      else setAuth({ state: "unreachable" });
    });
  }, [signedIn, signedOut]);
  useEffect(() => {
    onUnauthorized(signedOut);
    check();
  }, [check, signedOut]);
  useEffect(() => {
    if (auth.state !== "unreachable") return;
    const t = setInterval(check, 5000);
    return () => clearInterval(t);
  }, [auth.state, check]);

  // Leaving the "in" state closes the stream.
  useEffect(() => {
    if (auth.state !== "in") return;
    connectEvents();
    return disconnectEvents;
  }, [auth.state]);

  if (auth.state === "loading") return null;
  if (auth.state === "unreachable") {
    return (
      <div className="page-error" role="alert">
        <h1>The server could not be reached</h1>
        <p>This page opens by itself once it answers.</p>
        <p><button className="btn" type="button" onClick={check}>Try now</button></p>
      </div>
    );
  }
  if (auth.state === "out") return <SignIn onSignedIn={signedIn} />;
  return <Shell username={auth.username} onSignedOut={signedOut} />;
}
