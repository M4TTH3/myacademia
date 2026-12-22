// A new key's token lives only in this page's state until Done or leaving drops it. Never logged or stored.
// Connect Claude fills the token into the setups it shows, in the same way.

import { useEffect, useState, type SubmitEvent } from "react";
import { useApp } from "../app/context.tsx";
import { Bar } from "../components/Bar.tsx";
import { confirmDialog, promptDialog } from "../components/Dialog.tsx";
import { Icon } from "../components/Icon.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, why, type Key, type RepoState } from "../lib/api.ts";
import { relative } from "../lib/time.ts";

export function SettingsView() {
  const app = useApp();
  const [keys, setKeys] = useState<Key[] | null>(null);
  const [name, setName] = useState("");
  const [readOnly, setReadOnly] = useState(false);
  const [fresh, setFresh] = useState<{ name: string; token: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const [problem, setProblem] = useState("");
  const [repo, setRepo] = useState<RepoState | null>(null);

  const load = () => api.keys().then((r) => setKeys(r.keys ?? []), (e) => setProblem(why(e)));
  useEffect(() => {
    load();
    api.repo().then(setRepo, () => {});
  }, []);

  const create = async (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault();
    setProblem("");
    try {
      const r = await api.createKey(name.trim(), readOnly);
      setFresh({ name: r.key.name, token: r.token });
      setCopied(false);
      setName("");
      setReadOnly(false);
      load();
    } catch (err) {
      setProblem(why(err));
    }
  };

  const copy = async () => {
    if (!fresh) return;
    try {
      await navigator.clipboard.writeText(fresh.token);
      setCopied(true);
    } catch {
      setProblem("The key could not be copied. Select it and copy it by hand.");
    }
  };

  const revoke = async (k: Key) => {
    const ok = await confirmDialog({
      title: `Revoke ${k.name}?`,
      body: "Anything using this key stops working at once. This cannot be undone.",
      action: "Revoke key",
    });
    if (!ok) return;
    try {
      await api.revokeKey(k.id);
      toast(`Revoked ${k.name}`);
      load();
    } catch (e) {
      setProblem(why(e));
    }
  };

  const checkpoint = async () => {
    let committed: boolean | null = null;
    const msg = await promptDialog({
      title: "Save a checkpoint",
      label: "What is this point in time?",
      action: "Save checkpoint",
      submit: async (v) => {
        if (!v.trim()) return "Write a few words, such as Before the midterm.";
        try {
          committed = (await api.checkpoint(v.trim())).committed;
        } catch (e) {
          return why(e);
        }
      },
    });
    if (msg === null || committed === null) return;
    toast(committed ? "Checkpoint saved" : "Nothing has changed since the last save");
  };

  return (
    <>
      <Bar here="Settings" />
      <div className="page settings">
        <h1 className="page-title">Settings</h1>
        {problem && <div className="notice is-strong" role="alert"><span>{problem}</span></div>}

        <ConnectClaude keys={keys} created={load} />

        <section>
          <h2>API keys</h2>
          <p>A key lets Claude read and change your vault. Each key is shown once, when you create it.</p>
          {keys && keys.length > 0 && (
            <table className="listing">
              <thead><tr><th>Name</th><th className="hide-sm">Created</th><th>Last used</th><th className="hide-sm">Access</th><th><span className="sr-only">Actions</span></th></tr></thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id}>
                    <td>{k.name}</td>
                    <td className="hide-sm muted">{relative(k.createdAt)}</td>
                    <td className="muted">{k.lastUsedAt ? relative(k.lastUsedAt) : "Never"}</td>
                    <td className="hide-sm muted">{k.readOnly ? "Read only" : "Read and write"}</td>
                    <td><button className="btn btn-quiet" type="button" onClick={() => revoke(k)}>Revoke</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {keys && keys.length === 0 && <p className="muted">No keys yet.</p>}
          <form className="key-form" onSubmit={create}>
            <input className="field" type="text" placeholder="Name, such as Desktop PC" aria-label="Key name" required maxLength={64}
              value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" />
            <label className="check"><input type="checkbox" checked={readOnly} onChange={(e) => setReadOnly(e.target.checked)} /> Read only</label>
            <button className="btn btn-primary" type="submit">Create key</button>
          </form>
          {fresh && (
            <div className="once" role="status">
              <strong>Copy this key for {fresh.name} now. It will not be shown again.</strong>
              <code>{fresh.token}</code>
              <div className="row">
                <button className="btn" type="button" onClick={copy}><Icon name={copied ? "check" : "copy"} />{copied ? "Copied" : "Copy key"}</button>
                <button className="btn btn-quiet" type="button" onClick={() => setFresh(null)}>Done</button>
              </div>
            </div>
          )}
        </section>

        <section>
          <h2>History</h2>
          <p>Changes are saved to the history automatically, a few minutes after they are made. Save a checkpoint to mark a moment you may want to go back to.</p>
          {repo?.url && (
            <p className={repo.problem ? "repo-problem" : undefined}>
              {repo.problem
                ? <>The history is not being pushed to <code>{repo.url}</code>: {repo.problem}</>
                : <>The history is pushed to <code>{repo.url}</code> after each save.{repo.pushedAt && <> Last push: {relative(repo.pushedAt)}.</>}</>}
            </p>
          )}
          <button className="btn" type="button" onClick={checkpoint}>Save a checkpoint now</button>
        </section>

        <section>
          <h2>Backup</h2>
          <p>Download every note and file as one archive. Keys and sign-in details are never included.</p>
          <a className="btn" href="/api/backup" download><Icon name="download" />Download vault as .zip</a>
        </section>

        <section>
          <h2>Sign-in</h2>
          <p>Signed in as {app.username}. The username and password are set on the server and cannot be changed here.</p>
          <button className="btn" type="button" onClick={app.signOut}>Sign out</button>
        </section>
      </div>
    </>
  );
}

/** Creates a key for Claude and shows how to add it, in Claude desktop chat and in Claude Code. */
function ConnectClaude({ keys, created }: { keys: Key[] | null; created: () => void }) {
  const [token, setToken] = useState("");
  const [copied, setCopied] = useState("");
  const [problem, setProblem] = useState("");
  const origin = location.origin;
  const url = origin + "/mcp";
  const secure = location.protocol === "https:";

  // Each key needs a name of its own: Claude, then Claude 2.
  const taken = new Set((keys ?? []).map((k) => k.name.toLowerCase()));
  let free = "Claude";
  for (let n = 2; taken.has(free.toLowerCase()); n++) free = `Claude ${n}`;
  const [typed, setTyped] = useState<string | null>(null);
  const name = typed ?? free;

  const create = async (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault();
    setProblem("");
    try {
      setToken((await api.createKey(name.trim(), false)).token);
      setCopied("");
      setTyped(null);
      created();
    } catch (e) {
      setProblem(why(e));
    }
  };

  const copy = async (what: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(what);
    } catch {
      setProblem("That could not be copied. Select it and copy it by hand.");
    }
  };
  const copyButton = (what: string, label: string, text: string) => (
    <button className="btn" type="button" onClick={() => copy(what, text)}>
      <Icon name={copied === what ? "check" : "copy"} />{copied === what ? "Copied" : label}
    </button>
  );

  const command = `claude mcp add --transport http --scope user myacademia ${url} --header "Authorization: Bearer ${token}"`;
  const env = JSON.stringify({ env: { MYACADEMIA_URL: origin, MYACADEMIA_KEY: token } }, null, 2);

  return (
    <section>
      <h2>Connect Claude</h2>
      <p>Claude reaches your vault at {url} with a key of its own. Create one here, then add it in Claude.
        For a read-only connection, create a read-only key below and use it the same way.</p>
      {!secure && (
        <div className="notice is-strong" role="status">
          <span>This page is not on https. Claude desktop chat calls the server from Anthropic's cloud, so open myacademia at its public https address before you connect it.</span>
        </div>
      )}
      {problem && <div className="notice is-strong" role="alert"><span>{problem}</span></div>}
      {!token ? (
        <form className="key-form" onSubmit={create}>
          <input className="field" type="text" aria-label="Name for Claude's key" required maxLength={64} value={name}
            onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
          <button className="btn btn-primary" type="submit" disabled={!keys}>Create a key for Claude</button>
        </form>
      ) : (
        <>
          <div className="once" role="status">
            <strong>Copy this key now. It will not be shown again.</strong>
            <code>{token}</code>
            <div className="row">{copyButton("key", "Copy key", token)}</div>
          </div>
          <div className="once">
            <strong>Claude desktop chat</strong>
            <ol>
              <li>In Claude, open Settings, then Connectors, and choose Add custom connector.</li>
              <li>Name it myacademia and enter this URL.</li>
              <li>For authentication choose API key, and paste the key.</li>
            </ol>
            <code>{url}</code>
            <div className="row">{copyButton("url", "Copy URL", url)}</div>
          </div>
          <div className="once">
            <strong>Claude Code tab or terminal</strong>
            <p>Run this once. It adds myacademia for every project.</p>
            <code>{command}</code>
            <div className="row">{copyButton("command", "Copy command", command)}</div>
          </div>
          <div className="once">
            <strong>Uploads and large files from Claude Code</strong>
            <p>Add this to ~/.claude/settings.json, next to anything already in env. The vault-over-http skill uses it.</p>
            <code className="block">{env}</code>
            <div className="row">
              {copyButton("env", "Copy settings", env)}
              <button className="btn btn-quiet" type="button" onClick={() => setToken("")}>Done</button>
            </div>
          </div>
        </>
      )}
    </section>
  );
}
