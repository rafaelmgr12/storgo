# Go style and testing

These rules apply to new and changed Go code. They combine the conventions of
this codebase with the [references](#references) below. When a reference and
this guide differ, follow this guide.

Format with `gofmt` and pass `go vet` and `make lint`. CI enforces the
[lint rules](../.golangci.yml), which skip the original experiment. Older files may not follow every rule.
Fix them when you change that code for another reason, not in unrelated PRs.

## Design

- Keep functions small and focused. Handle errors first and return early, so
  the normal path stays at the lowest indentation.
- Define an interface in the package that uses it, with only the methods it
  needs. Wait for a real consumer before adding one. Return concrete types.
- Pass dependencies to constructors. Avoid mutable globals and `init` functions.
- Prefer synchronous functions. Let the caller decide to run them concurrently.
- Return an extra `bool` or `error` instead of a special value such as `-1`.
- Use an options struct when a function needs many or optional settings, as
  `node.Options` does.
- Copy a slice or map before storing it or returning internal state, unless
  the documentation transfers ownership.
- Prefer the standard library. Justify each new dependency in the PR.

## Go version

`go.mod` declares Go 1.26, and CI builds with 1.26. Do not use
language features or library APIs from newer releases. Loop variables are new in
each iteration, so do not copy them before a closure captures one.

The Go team supports the two latest major releases. Raise the version in
`go.mod`, the Dockerfile and CI together before the current one loses support.

## Errors

- Check every error. Use `_ =` only when ignoring it is deliberate and the
  reason is clear. `defer f.Close()` is fine for a file you only read. For a
  file you wrote, return the close error.
- Handle an error once. Either return it or log it, not both.
- Add what the caller does not know: `fmt.Errorf("open object: %w", err)`.
  Skip phrases such as "failed to". Use lowercase text and no final period.
- Wrap with `%w` when callers may inspect the cause. That makes the cause part
  of the contract. Use `%v` to hide it.
- Export a sentinel such as `ErrObjectNotFound` only when callers must tell the
  case apart. Compare with `errors.Is` or `errors.As`, never by text.
- Keep cleanup failures with `errors.Join`.
- Return errors from packages. Call `os.Exit` or `log.Fatal` only in `main`,
  and do not use `panic` for expected failures.
- Use the two-value form of type assertions.
- HTTP responses use fixed messages. Do not expose internal errors in them.

## Concurrency

- Take `context.Context` as the first parameter of blocking operations and
  honor cancellation. Do not store it in a struct.
- Give every goroutine an owner that stops it and waits for it to exit.
- Use unbuffered channels or a buffer of one. Explain any other size: what
  bounds it, and what happens when it fills.
- State the direction of channel parameters.
- Keep a mutex next to the fields it protects. Do not copy a struct that
  contains one, and do not hold it during I/O.
- Document whether a type is safe for concurrent use when it is not obvious.

## I/O and untrusted input

- Set deadlines on network I/O. Bound every size, count and allocation that a
  peer or client controls.
- Validate object IDs before building a path from them.
- Stream object bytes. Do not load a whole object into memory.
- Release resources with `defer` right after acquiring them. State who closes a
  reader or connection when it is not obvious.
- Use `crypto/rand` for identifiers and secrets.

## Names and comments

- Use short names in small scopes and more descriptive ones in larger scopes.
  Keep receiver names short and consistent. Do not use `this` or `self`.
- Keep initialisms in one case: `nodeID`, `ServeHTTP`, `baseURL`.
- Do not repeat the package in a name: `catalog.Open`, not
  `catalog.OpenCatalog`.
- Name packages after what they provide. Avoid `utils`, `common` and `helpers`.
- Watch for `:=` creating a new variable in an inner scope.
- Document exported identifiers in full sentences that start with their name.
- Explain guarantees, ownership and reasons. Do not narrate the code.
- Use constants such as `http.StatusNotFound` instead of numbers.
- Keep blank imports in `main` or tests. The SQLite driver in
  `internal/catalog` is the exception.

## Performance

Prefer clear code until a benchmark shows a problem. Include measurements from
before and after with any change made for speed.

## Testing

- Use the standard `testing` package. Do not add an assertion library.
- Name tests after behavior, such as `TestReconcileContinuesAfterPeerFailure`.
- Show the input, the result and the expectation:
  `t.Errorf("ValidObjectID(%q) = %v, want %v", id, got, want)`.
- Use table tests with `t.Run` for variations of one behavior. Write separate
  tests when the cases need different logic.
- Use `t.Fatal` when the test cannot continue and `t.Error` otherwise. Never
  call `t.Fatal` from another goroutine.
- Use real files in `t.TempDir()` and real loopback connections on port `0`.
  Use small fakes for failures that are hard to trigger.
- Test failure paths too: cancellation, truncated input, wrong digests and
  restarts.
- Do not wait with a fixed `time.Sleep`. Synchronize with channels, inject the
  wait, or poll with a deadline.
- Call `t.Helper()` in helpers and release resources with `t.Cleanup`.
- Consider a fuzz test for code that decodes bytes from a peer or client.
- A bug fix needs a test that fails without it.

Run `make check` before opening a PR. The race detector finds only races in
code that the tests execute, so cover concurrent paths.

## Dependencies and security

- Review what changed before updating a dependency. Keep updates in their own PR.
- Run `make vuln` after a dependency or Go version change. CI runs it on every
  PR, so a newly published vulnerability can fail an unrelated change. Fix it in
  a separate PR.

## References

- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)
- [Effective Go](https://go.dev/doc/effective_go)
- [Google Go Style Best Practices](https://google.github.io/styleguide/go/best-practices)
- [Uber Go Style Guide](https://github.com/uber-go/guide)
- [Go security best practices](https://go.dev/doc/security/best-practices)
