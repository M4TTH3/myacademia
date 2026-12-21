# Development

```bash
make check       # Go vet, tests and build. Needs jj
make web-check   # web typecheck and tests
```

The canary test runs the real server and checks that the password, API keys
and session tokens never show up in logs, data, responses or history.
`testdata/sample-vault/` is a small invented vault the tests use.

## Web app

React and TypeScript, built with Vite. Everything is bundled, and the
Content-Security-Policy allows nothing else.

- `src/markdown/syntax.ts` is the markdown-it plugin for the note syntax
  and `plugins.ts` its plugins. It follows `internal/syntax`, and both are
  tested against `internal/syntax/testdata/cases.json`: change a rule in
  both, then run `go test ./internal/syntax -args -update` and read the diff.
  `closing.ts` finds the line that closes a `:::` container by following
  goldmark's block rules, which differ from markdown-it's in places.
  Notes render as React elements, so raw HTML shows as text.
- `src/lib/links.ts` resolves links like `internal/index/links.go`. Keep
  the two in step.
- The CSRF token is kept in memory, never in storage.
- `assets/` is cached for a year. A tab left open across an upgrade reloads
  once.
