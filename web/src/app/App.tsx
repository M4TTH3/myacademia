import { useCallback, useEffect, useState } from "react";
import { api, onUnauthorized, setCsrf } from "../lib/api.ts";
import { connectEvents, disconnectEvents } from "../lib/events.ts";
import { SignIn } from "../views/SignIn.tsx";
import { Shell } from "./Shell.tsx";

type Auth = { state: "loading" } | { state: "out" } | { state: "in"; username: string };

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

  useEffect(() => {
    onUnauthorized(signedOut);
    api.me().then((me) => signedIn(me.username, me.csrfToken ?? ""), signedOut);
  }, [signedIn, signedOut]);

  // Leaving the "in" state closes the stream.
  useEffect(() => {
    if (auth.state !== "in") return;
    connectEvents();
    return disconnectEvents;
  }, [auth.state]);

  if (auth.state === "loading") return null;
  if (auth.state === "out") return <SignIn onSignedIn={signedIn} />;
  return <Shell username={auth.username} onSignedOut={signedOut} />;
}
