# RFC 0005 — HTTP routing and middleware

| Field | Value |
| --- | --- |
| Status | Accepted in [#110](https://github.com/rafaelmgr12/storgo/pull/110). |
| Baseline | [Storgo at 4f0345a](https://github.com/rafaelmgr12/storgo/tree/4f0345a865f2776cfa4eb0d3d9cb482035ae168b) |
| Decision | Use Chi v5 for inbound routing and standard Go transports for outbound HTTP. |

## What changes for users

Operators keep the same [HTTP API and CLI](../v0.3.md), including errors,
timeouts and streaming. Developers gain a place to add middleware to either
side of an HTTP exchange without editing every operation.

## Why change the current design?

Adding an endpoint today means checking path recognition, dispatch and
method errors in [handler.go](../../internal/httpapi/handler.go).
[Observe](../../internal/httpapi/observability.go) also matches paths and
serves metrics itself. A wrapper inside Observe can miss a metrics request.
A wrapper outside the node handler can hide its replication counters.

The [client](../../internal/httpclient/client.go) already accepts an
`*http.Client`. Callers can wrap its transport today, but must handle the
default transport, wrapper order and reuse of a shared client themselves.

## Proposed decision

- Keep [Serve](../../internal/httpapi/server.go) responsible for listening
  and shutdown. Confine Chi to route registration and route metadata in
  `internal/httpapi`. Use `http.Handler` for the server boundary and
  `func(http.Handler) http.Handler` for middleware.
- Keep the concrete node dependency from [RFC 0001](0001-go-interfaces-and-object-transfers.md).
  Revise its internal observation wiring so metrics are a regular route,
  all endpoints share middleware and replication counters come from the node.
- Compose optional `http.RoundTripper` wrappers once when constructing the
  outbound client. Keep transport policies separate from inbound routing.

## Alternatives and tradeoffs

| Option | Consequence |
| --- | --- |
| Keep manual dispatch | No new dependency. Every new route still has to agree with private metric labels and error dispatch. |
| Use Go's ServeMux | Method patterns and path values cover most routes. Automatic path redirects, implicit HEAD handling and default errors need compatibility work. |
| Use Chi v5 | Route groups, scoped middleware and custom error handlers work with Go handlers. We take on one dependency and still need explicit compatibility checks. |
| Define a Storgo router interface | A second routing API would duplicate method registration and grouping before a second implementation needs them. |

The expected benefit is one place to review route policy. No throughput or
line-count improvement is assumed. If compatibility requires duplicating the
route table, revisit the router choice before adoption.

## Scope and approval

Authentication, TLS, retries, rate limits, new flags, P2P and storage changes
are outside this decision. Keep the loopback defaults and trusted-network
requirement. Review the RFC, technical specification and implementation plan
before starting implementation. Only a maintainer can accept this proposal.
