# Tech Spec 0005 — HTTP routing and middleware

| Field | Value |
| --- | --- |
| Status | Proposed |
| Decision | [RFC 0005](../rfcs/0005-http-routing.md) |
| Compatibility baseline | [HTTP API](../v0.3.md) at [4f0345a](https://github.com/rafaelmgr12/storgo/tree/4f0345a865f2776cfa4eb0d3d9cb482035ae168b) |

## Server boundary

[Serve](../../internal/httpapi/server.go) owns the listener, five-second
header timeout and five-second shutdown window. It accepts an `http.Handler`.
Only the route adapter in `internal/httpapi` imports Chi v5.

Keep `NewHandler(n)` valid. Accept optional Go HTTP middleware and run it
in registration order. The first wrapper sees the request first and the
response last. A wrapper may stop dispatch. The daemon uses an observed
handler that records status and duration even when a wrapper stops the chain.
Register `GET /metrics` as a route on this handler so the same middleware
covers it. Keep the plain handler free of metrics and logging.

## Dispatch and errors

Use the decoded URL path. Pass the full suffix after a recognized ID prefix
to the operation, including empty and multi-segment suffixes. Keep query
parameters separate. Avoid automatic redirects and implicit HEAD handling.
Preserve the [JSON error responses](../../internal/httpapi/handler.go).

| Request | Required behavior |
| --- | --- |
| Unknown path or wrong method on a fixed path | 404 without Allow, including GET /objects and HEAD /health |
| Wrong method on /objects/{id} | 405 with Allow set to GET |
| Wrong method on /replicate/{id}, /fetch/{id} or /reconcile/{id} | 405 with Allow set to POST |
| /catalog/{id} with publishing disabled | 404 for every method, without revealing supported methods |
| Wrong method on an enabled catalog | 405 with Allow set to PUT, DELETE in that order |
| GET /objects/invalid or GET /objects/a/b | 400 from ID validation |
| Upload larger than 64 MiB | 413, without publishing an object |

Keep the 16 KiB reconciliation body limit and the range of 1 to 32 peers.
Stream downloads and propagate request cancellation to peer operations.

## Observability

Read the matched template after dispatch. Keep labels such as
`/objects/{id}` even for invalid IDs. Use `other` for unmatched or
unrouted requests. Preserve the method buckets GET, POST and OTHER and
the existing status classes. Do not log IDs, raw URLs, queries or peer
addresses. Read replication outcomes directly from the node so an extra
handler wrapper cannot hide them. A single HTTP request may contact
several peers.

## Client boundary

[New](../../internal/httpclient/client.go) keeps its base URL and optional
`*http.Client` arguments. Additional middleware has the form
`func(http.RoundTripper) http.RoundTripper`. Build the chain once, from
last to first, so requests enter in registration order. Reject a nil
wrapper or a nil returned transport during construction.

- With no wrappers, preserve the existing client behavior. A nil client
  selects the two-minute timeout. Preserve an explicit zero timeout.
- With wrappers, copy the client configuration before replacing its
  transport. Wrap the supplied transport or `http.DefaultTransport`.
  Share its connection pool, cookie jar and redirect policy.
- Each redirect is a separate round trip. Wrappers must be concurrency-safe,
  honor cancellation, clone requests before editing headers and check the
  destination before forwarding sensitive headers.
- Keep request escaping and body ownership unchanged. The caller owns the
  input reader and output writer. The transport closes the request body.
  The client closes the response body, streams successful bytes and reads
  at most 4096 bytes for error decoding. Return partial-copy errors to the
  caller. Do not add automatic retries.

No CLI flags, stored data, peer messages or authentication policy change.
