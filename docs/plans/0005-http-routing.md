# Implementation Plan 0005 — HTTP routing and middleware

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0005](../rfcs/0005-http-routing.md) |
| Contracts | [Tech Spec 0005](../tech-specs/0005-http-routing.md) |
| Starting point | [4f0345a](https://github.com/rafaelmgr12/storgo/tree/4f0345a865f2776cfa4eb0d3d9cb482035ae168b) |

Keep the existing [CLI and HTTP API](../v0.3.md) working throughout.
Review the RFC, technical specification and this plan in order. Wait for
maintainer approval before starting the implementation PRs.

## Review sequence after approval

### 1. Server routing

Replace the dispatch switch in `internal/httpapi` with Chi v5. Keep
the listener lifecycle in [Serve](../../internal/httpapi/server.go).
Wire the observed handler in [storgod](../../cmd/storgod/serve.go) and
update the HTTP guide. Include the module entries and server tests.

- Exercise the specification's routing table, including HEAD, unknown
  verbs, escaped paths, empty suffixes and both catalog modes. Check the
  JSON body and Allow header as well as the status.
- Register two wrappers. Verify their order on ordinary requests and
  `/metrics`. Stop a request in a wrapper and verify that the endpoint
  cannot run. Confirm that replication counters survive wrapping.
- Send a private object ID and peer address. Fail if either appears in
  request logs or metrics. Check bounded labels on invalid and unknown paths.
- Check upload limits and graceful shutdown. Run `make vuln` for Chi.
  Reconsider the dependency if matching requires a second route table.

### 2. Client transport

Add optional transport middleware to [the client](../../internal/httpclient/client.go).
Keep the CLI defaults and update the HTTP guide. Include client tests.

- Verify wrapper order on a TLS test server and across redirects. Check
  that the caller's transport, timeout and redirect policy are preserved.
- Exercise nil client and nil transport defaults, invalid middleware,
  cancellation and truncated downloads. Verify partial bytes reach the
  writer and the copy error reaches the caller.
- Use a loopback server that requires a test header. Send an upload and
  download through the client chain. Compare the bytes and verify that
  requests without the header cannot reach the metrics handler.

## Checks and rollback

Follow the [contribution rules](../CONTRIBUTING.md) for each PR. Include
tests in the same change as the behavior they exercise. Run the following
on each step and record the results and any skipped checks.

```sh
gofmt -l .
go test -race ./internal/httpapi ./internal/httpclient ./cmd/storgod
make lint
make check
```

For the combined result, build baseline and candidate binaries separately.
Set `STORGO_BASELINE_BIN` and `STORGO_CANDIDATE_BIN` to their paths and
`STORGO_PEER_BIN` to the baseline. Run
`go test ./cmd/storgod -run Compatibility -count=1 -v` and confirm that
binary, pull and PeerID checks execute without skips.

If a step breaks compatibility, revert that step and any dependent changes.
Remove the Chi module entries with the server change. No configuration,
catalog or object migration is required.
