# Agent rules for apple-music-bridge

A macOS menu bar program in Go. It runs an HTTP + SSE server for Bitfocus
Companion and controls Music through `osascript`. Read `docs/DEVELOPING.md` for
build and release steps, and `docs/API.md` before touching the wire format.
Changelog rules live in `CLAUDE.md`; follow them.

## Done means all of these pass

    gofmt -l .                       # must print nothing
    golangci-lint run                # zero findings
    go test -race -shuffle=on ./...  # zero failures
    govulncheck ./...                # after any dependency change, and before a release

Say which of these you ran. If you could not run one, say so. Do not report
"should work".

Install once: `brew install golangci-lint` and
`go install golang.org/x/vuln/cmd/govulncheck@latest`.

## Go version and idioms

- Target the `go` line in `go.mod`. Use what that version offers: `any`,
  `slices`, `maps`, `min`/`max`, `for i := range n`, `t.Context()`, `log/slog`.
  Do not write `interface{}`, `ioutil`, or `i := i` loop-variable copies.
- Standard library first. Add a dependency only when the standard library
  cannot do the job, and say why in the PR. Confirm the module and every symbol
  you import actually exist; never guess an API. Run `go mod tidy` and
  `go mod verify` after changing dependencies.
- Keep code plain. No generics, reflection or new abstractions unless the
  second real caller exists. Define small interfaces where they are consumed.
- Package names are short and describe a domain. No `util`, `common` or `helpers`.

## Errors

- Return errors; do not `panic` for operational failures.
- Wrap with context: `fmt.Errorf("starting server: %w", err)`. Use `%v` instead
  of `%w` when the cause should not become part of the package's API.
- Handle each error once: return it or log it, never both.
- Compare with `errors.Is` / `errors.As`, never `==` or string matching.
- Check `Close()` errors on anything written to. `_ = err` needs a comment
  saying why.
- A failure the user can act on must reach the user in plain words (UI or API
  response). Never let it fail visible only in the log.

## Context and concurrency

- `ctx context.Context` is the first parameter of anything that blocks or does
  I/O. Do not store a context in a struct.
- Every goroutine has a stop condition (context, closed channel) and an owner
  that waits for it (`sync.WaitGroup` or `errgroup`). No fire-and-forget `go`.
- Structs holding a `sync.Mutex` use pointer receivers and are never copied.
  Do not embed the mutex.
- Run tests with `-race`. Fix races; do not add sleeps to hide them.

## Security rules specific to this project

- **osascript:** the one JXA script in `internal/music/music.js` is fixed. Values
  reach it only as arguments (`argv`). Never build script text from request data,
  config or file contents. Invoke binaries with `exec.CommandContext`, an
  absolute path and a separate argument list. Never `sh -c`.
- **Listening:** the server binds one configured address and never `0.0.0.0` or
  `::`. Keep it that way. Do not add a listener, a debug endpoint or CORS
  headers without asking.
- **Config file:** it stays mode `0600`. Keep real settings out of commits, tests
  and fixtures.
- **Requests:** cap bodies with `http.MaxBytesReader` and decode into typed
  structs. Reject unknown or malformed input with a clear error.
- **HTTP servers and clients:** every `http.Server` sets `ReadHeaderTimeout`
  (add the other timeouts if a handler streams nothing). Every outbound call
  has a context deadline or a client `Timeout`. The only outbound calls are
  the update check and the download of the release zip and its `.sig` from the
  project's own release URL (see `docs/DEVELOPING.md`). They happen when the
  owner chooses them from the menu (the download after a second confirmation),
  or when Companion sends `update` and the menu allows that. Do not add telemetry or other network calls.
- **Randomness:** `crypto/rand` for IDs and anything an attacker must not
  guess. `math/rand` is fine for non-security jitter and tests.
- **Files and paths:** treat paths from requests or config as untrusted. Use
  `filepath.IsLocal` or `os.Root`, not `filepath.Clean` alone, and watch
  symlinks.
- **Integers:** check bounds before narrowing conversions (gosec G115).
- **Suppressions:** `//nolint:<linter> // reason` names the linter and gives a
  reason. Do not disable a linter globally to make code pass.

## Tests

- Table-driven where cases share a shape. Use `t.Helper`, `t.TempDir`,
  `t.Cleanup`, `t.Context()`.
- Tests never drive the real Music app or the network. Use the fake `osascript`
  binary and `httptest` as the existing tests do.
- Assert behavior and failure paths, not the implementation. A new bug fix
  starts with a test that fails without it.
- Changing the API means updating `api/examples/*.json` and `docs/API.md`
  together. `examples_test.go` checks the examples.

## Do not

- Add `util`-style packages, global mutable state, or `init()` side effects.
- Use `http.DefaultClient` or bare `http.ListenAndServe` for anything long-lived
  or exposed. Short calls under a context deadline are acceptable.
- Add comments that repeat the code, or error strings that start with a capital
  letter or end with punctuation.
- Commit, push or merge without being asked.
