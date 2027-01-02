# Tech Spec 0003 — Pull-based object replication

| Field | Value |
| --- | --- |
| Status | Approved in [#83](https://github.com/rafaelmgr12/storgo/pull/83). [Pilot guide](../v0.5.md). |
| Decision | [RFC 0003](../rfcs/0003-pull-based-object-replication.md) · [Implementation plan](../plans/0003-pull-based-object-replication.md) |
| Baseline | [`9764511`](https://github.com/rafaelmgr12/storgo/tree/976451195437cc8dfcdb605ab5a66da757ec39dc) · `storgod` v0.4 |
| Target | One shared collection on A, one configured source on B, trusted network |

**A chooses what to advertise. B decides what to fetch.** A confirms that an
ID joined the collection. Only B knows whether it stored the object. The
source cannot tell a user it is safe to disconnect. Folder delivery,
deletion, repair, acknowledgements to A and automatic republication stay
outside this milestone.

## 1. Operator contract

Both roles default to off. Extend [serve](../../cmd/storgod/serve.go) with
the options below. Flags override environment variables. Reject invalid
values before starting the manager.

| Flag | Environment variable | Meaning |
| --- | --- | --- |
| `-publish-catalog` | `STORGO_PUBLISH_CATALOG` | Boolean, default false. Enable the shared catalog and selection commands. |
| `-pull-from` | `STORGO_PULL_FROM` | One explicit TCP host and numeric port, default empty. |
| `-pull-id` | `STORGO_PULL_ID` | Expected source node ID, default empty. |

The two pull fields must both be absent or both be present. Require a
nonempty host, port 1–65535 and 64 lowercase hex digits for the expected
[identity](../../internal/identity/identity.go). Reject the local ID. Supply the
same settings on restart through the service configuration. Do not learn or
replace the ID from a remote reply. Neither role implies the other.

**Later change.** `serve` no longer accepts these flags. Use the variables above or
the matching keys in the [settings file](../v0.3.md#configuration).

### Local walkthrough

Run each server in its own terminal. This example assumes a candidate binary
on PATH, curl and jq.

```sh
# Terminal A
STORGO_DATA_DIR=./a STORGO_HTTP_ADDR=127.0.0.1:8080 \
  STORGO_P2P_ADDR=127.0.0.1:7000 STORGO_PUBLISH_CATALOG=true storgod serve
```

```sh
# Terminal B, before starting the destination
id=$(storgod put -api http://127.0.0.1:8080 README.md | jq -er .id)
storgod share -api http://127.0.0.1:8080 "$id"
source_id=$(curl -fsS http://127.0.0.1:8080/health | jq -er .node_id)
STORGO_DATA_DIR=./b STORGO_HTTP_ADDR=127.0.0.1:8081 \
  STORGO_P2P_ADDR=127.0.0.1:7001 STORGO_PULL_FROM=127.0.0.1:7000 \
  STORGO_PULL_ID="$source_id" storgod serve
```

After B reports a complete cycle, read the same ID from B with
`storgod get -api http://127.0.0.1:8081 ID` and compare the bytes to README.md.
In a real deployment obtain the expected ID directly from the source owner.

### Explicit selection

Extend [CLI dispatch](../../cmd/storgod/client.go), the
[HTTP client](../../internal/httpclient/client.go) and the
[route matcher](../../internal/httpapi/handler.go). Both commands accept one
object ID and an optional `-api`. The HTTP request body is empty.

| Command | Route | Successful response |
| --- | --- | --- |
| `storgod share ID` | `PUT /catalog/{id}` | 200 and `{"shared":true}` after commit, including a repeated selection of a valid object |
| `storgod unshare ID` | `DELETE /catalog/{id}` | 200 and `{"shared":false}` after commit, including an absent selection |

Keep the route disabled (404) unless publication is enabled. For enabled
routes return 405 for unsupported methods, 400 for a malformed ID, 404 for
missing source bytes on share, 409 for corrupt content, 413 above 64 MiB,
503 for unavailable catalog storage and 500 for other local I/O errors.
Use the existing JSON error envelope and nonzero CLI exit on failure.
Unshare must work even if the object has disappeared. It removes only the
selection. It cannot recall delivered bytes or cancel a fetch already chosen
from a page. Ordinary upload and incoming transfers never select an ID.

**Trust boundary.** Keep the HTTP administration listener on loopback for
the pilot. With publishing enabled, anyone who can reach it can change
the selection. Any reachable peer
can read a published catalog. The [manual get path](../../internal/node/peer/transfer.go)
still serves known IDs independently of membership. Identity comparisons
catch configuration mistakes. They provide no authentication or encryption.

## 2. Ownership and lifecycle

```mermaid
flowchart TD
    Serve["storgod serve"] --> N["internal/node"]
    N -->|Publishing enabled| C["internal/catalog"]
    C --> DB[("catalog.db")]
    N -->|Pull enabled| M["internal/replication"]
    M -->|List, Fetch, Has| P["internal/node/pull"]
    P -->|List and Fetch| T["internal/node/peer"]
    T -->|Catalog pages| Call["p2p.Call"]
    T -->|Serve selected IDs| C
    T --> S["ObjectStore"]
    P -->|Has| S
```

The [node](../../internal/node/node.go) wires dependencies and owns shutdown.
`node.New` keeps both roles disabled. `node.NewWithOptions` starts the
configured roles. The [pull adapter](../../internal/node/pull/adapter.go)
maps identity and protocol errors from [peer](../../internal/node/peer/)
to manager errors. Neither subpackage imports the parent.
The manager consumes these internal Go contracts.

```go
type Page struct {
    IDs  []string
    Next string // empty only for a terminal page
}

type Source interface {
    List(ctx context.Context, after string) (Page, error)
    Fetch(ctx context.Context, id string) error
}

type Local interface {
    Has(id string) (bool, error)
}
```

- The source adapter binds one address and expected ID. It validates wire
  replies before returning a page. Fetch succeeds only after verified local
  publication. Both calls wrap a common identity mismatch sentinel that
  the manager can detect with `errors.Is`.
- The local adapter uses [ObjectStore.Get](../../internal/store/object_store.go)
  and closes each reader immediately. Only `ErrObjectNotFound` maps to
  `false, nil`. Other open or close failures count as local errors.
  A presence check does not rehash an existing file.
- The catalog owns SQL and exposes context-aware share, unshare and page
  operations. The node supplies object verification. The manager never
  calls SQL, reads frames or writes files directly.

**Startup.** Load identity, validate options, open and check the catalog
only for a publisher, then start the existing peer listener. Launch one
manager goroutine only for a configured pull source. On partial startup
failure, release acquired resources in reverse order. A missing remote peer
does not fail startup or change local `/ready`.

**Shutdown.** Derive a cancellable context from the service. Both parent
cancellation and node close must stop the manager. On HTTP exit, including
a bind failure, cancel pending calls and timer waits, stop peer admission,
drain handlers and join the manager before closing SQLite. Reject new
catalog operations during close and wait for in-flight operations. Preserve
the [HTTP drain](../../internal/httpapi/server.go) and the peer listener's
ownership of sockets. Do not hold locks across network or filesystem I/O.

## 3. SQLite catalog

Use `database/sql` with [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite)
to preserve the [CGO-disabled build](../../Dockerfile). Pin the driver and
its compatible dependencies in the catalog PR after checking the project's
[Go version](../../go.mod), Linux and macOS. Report any required toolchain
change separately before raising the minimum version.

The [migration runner](../../internal/sqlitedb/migrate.go) reads the embedded
[versioned SQL files](../../internal/catalog/migrations). Version 1 matches
the original catalog, including its existing `user_version`. On startup the
runner checks the installed schema against an in-memory database built from
the same migrations. It applies pending versions and updates the version
in one transaction. It rejects gaps, schema drift and newer versions.
[sqlc](../../sqlc.yaml) reads the same files to generate typed
[queries](../../internal/catalog/queries.sql) for shares, removals, both
page scans and availability updates. See the [development workflow](../commands.md#catalog-migrations-and-sqlc).

Keep `<data>/catalog.db` outside `storage/`, private to the node's OS user.
Use a single pooled connection, rollback journaling, synchronous FULL and
a bounded busy timeout of 2 seconds. Apply connection settings on every
open, including replacements. Use parameterized SQL. Create the schema
and set `user_version` in one transaction for a fresh database. Reject
unknown versions or unexpected existing tables. Never silently replace an
unreadable database.

```sql
CREATE TABLE shared_objects (
    object_id TEXT PRIMARY KEY COLLATE BINARY
        CHECK (length(object_id) = 64 AND object_id NOT GLOB '*[^0-9a-f]*'),
    available INTEGER NOT NULL CHECK (available IN (0, 1))
) WITHOUT ROWID;
CREATE INDEX listed_objects ON shared_objects(available, object_id);
PRAGMA user_version = 1;
```

Membership records user intent. `available` records the last local check.
For share, verify canonical ID, call `OpenVerified`, enforce the 64 MiB
limit and close the reader before writing. Insert with `available=1`, or
set it to 1 on an ID conflict. Unshare deletes that row only. Order
concurrent changes by commit. A crash before commit leaves the previous
selection intact. If the response was lost, repeating the command is safe.

At publisher startup walk **all** rows, including unavailable entries, in
bounded ID order. Close each result set before verifying bytes or starting
a write transaction. Check each selected object as on share, then update
availability for that batch. Check cancellation between objects. Finish
before serving pages. Report unavailable entries as a count and continue
serving valid ones. A restored entry becomes visible after successful
reselection or the next startup check. A database failure at startup fails
publisher startup. A runtime SQL failure returns an error, never a
fabricated empty page. Restore a lost selection from backup or reselect
explicitly. Never derive membership by scanning the store.

### Page query

```sql
SELECT object_id FROM shared_objects
WHERE available = 1
ORDER BY object_id LIMIT 257;

SELECT object_id FROM shared_objects
WHERE available = 1 AND object_id > ?
ORDER BY object_id LIMIT 257;
```

Use the first statement for the initial request. On subsequent requests bind
the exclusive cursor. Read at most 257 rows, check iteration errors and
release the read before responding. Emit at most 256 IDs. If row 257 exists,
return **row 256** as the cursor. Otherwise return null. This gives two
requests for 512 IDs and one for an empty catalog. No collection cap applies.
Each page is a separate snapshot. Inserts behind the cursor wait for the
next scan. Never hold a database transaction across a download.

## 4. TCP v1 extension

Reuse the [current framing](../../pkg/p2p/frame.go), one request and one
response per connection, with no raw payload for a catalog page. Add a
`catalog` case to the existing dispatcher. Pass the listener context to
the query. Use a dedicated page codec so existing `hello`, `put`, `get`
and error encodings stay compatible. Each line below is a separate JSON
frame payload. The last line illustrates a disabled publisher.

```jsonl
{"type":"catalog"}
{"type":"catalog","after":"0000000000000000000000000000000000000000000000000000000000000100"}
{"type":"catalog_page","node_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ids":["0000000000000000000000000000000000000000000000000000000000000101"],"next_cursor":null}
{"type":"error","error":"catalog unavailable"}
```

- The first request omits `after`. Otherwise require a canonical ID. Reject
  invalid cursors with `{"type":"error","error":"invalid cursor"}` before
  querying. Disabled publishing and database errors return the same bounded
  unavailable response. No database paths or SQL errors cross the wire.
- Use [p2p.Call](../../pkg/p2p/call.go) for each page. Require all four
  success fields and distinguish missing fields from JSON null. Require
  the expected node ID, a non-null array of 0–256 canonical IDs in strictly
  increasing order above `after`, and either a null cursor or the last ID
  of a full page. Validate the whole frame before fetching. Reject malformed
  frames, duplicate keys, trailing JSON and wrong types. Only an explicit
  empty array with a null cursor represents an empty page.
- A legacy peer can return `unknown request`. Treat that as unavailable.
  Do not fall back to listing local objects, changing the source or pushing.
- Each automatic fetch opens its own connection. In the existing
  [fetch path](../../internal/node/peer/transfer.go), check the claimed source
  again on every successful object header before passing bytes to
  `PutVerified`. A missing or different source ID on that header aborts
  the cycle. Explicit error frames are object failures. Keep the manual
  fetch contract unchanged. Verify object ID, allowed size, length and digest
  through the existing path. Never replace a corrupt local destination.
- Preserve the [connection budgets](../../internal/peerconn/outbound.go).
  A page has one 30-second dial and I/O budget. Object transfers have
  separate 30-second dial and I/O budgets. Earlier context deadlines win.

## 5. Reconciliation and diagnostics

Start a cycle immediately. Process each validated page and each ID in order.
Skip present objects. Fetch only explicit absences. Follow a non-null cursor
immediately. After the cycle, discard its cursor and wait **30 seconds from
completion** using a cancellable timer. No overlapping cycles, queued ticks,
persistent jobs or retry within a cycle. Inject a wait function in tests.

| Event | Action and result |
| --- | --- |
| Terminal page with no failures | Record `complete`, including a valid empty selection. |
| First page unavailable or malformed | Record `unavailable`. No object request for this cycle. |
| Later page unavailable or malformed | Record `partial`. Keep previously published objects and stop. |
| Local check, remote object or verification failure | Count the failure, continue to subsequent IDs and pages, then record `partial`. |
| Source identity mismatch | Abort immediately. Record `unavailable` before the first accepted page or `partial` thereafter. |
| Service cancellation | Stop the scan and record `interrupted` if active. Exit without another wait. Cancellation during the wait exits directly. |

Emit one structured `pull_cycle` log per started cycle with `outcome`,
`duration_ms`, `pages`, `advertised`, `present`, `received`, `failed` and a
bounded first error class (none, network, protocol, identity, local,
transfer or canceled). Count only validated pages and their advertised
IDs. Count each processed ID once. Unvisited IDs after an abort may leave
the three object counters below the advertised count. Omit raw errors,
addresses, paths, IDs and cursors. Preserve HTTP route templates and
[push counters](../../internal/httpapi/observability.go). These summaries
describe the local scan and give A no remote delivery guarantee.

With N advertised IDs, a stable scan needs max(1, ceil(N / 256)) page calls
and N local checks. Keep one page and one streamed download in flight.
The [implementation plan](../plans/0003-pull-based-object-replication.md)
defines fault injection, compatibility checks and rollback.
