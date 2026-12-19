# Development

## Tests

```bash
make check       # Go: vet, tests and build. Needs jj, not Node.
make web-check   # the web app's typecheck and tests
```

`make check` includes the canary test. It starts the real server with canary
credentials, drives every endpoint and MCP tool, and checks that the
password, API keys and session tokens appear nowhere: not in the logs, the
data directory, any response, the unpacked zips or the jj history.

`testdata/sample-vault/` is a small invented vault in the note formats the
app is built for. Tests use it, and `make sample` copies it in to try the
app.

## The web app

React and TypeScript, built with Vite into `web/dist`. Everything it loads
comes from the server: fonts, KaTeX and pdf.js are bundled, and the server's
Content-Security-Policy allows nothing else.

- `src/markdown/obsidian.ts` is the markdown-it plugin for Obsidian syntax.
  Notes are rendered as React elements, so no HTML from a note reaches the
  page. Raw HTML in notes shows as text.
- `src/lib/links.ts` resolves `[[links]]` like the server's
  `internal/index/links.go`. Keep the two in step.
- The CSRF token lives in memory only. `localStorage` holds only the theme,
  the sidebar state and the dashboard's Week or List choice.
- Browsers keep the files in `assets/`, which are named by their content,
  for a year, and check everything else with the server on each use. A tab
  left open across an upgrade asks for code the new build no longer has.
  It then reloads once (`sessionStorage` keeps the time, so it never loops).
- On touch screens small controls get larger tap targets, and the look is
  otherwise the same.
