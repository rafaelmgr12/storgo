# RFC 0003 — Pull-based object replication

| Field | Value |
| --- | --- |
| Status | Accepted in [#82](https://github.com/rafaelmgr12/storgo/pull/82). [Pilot guide](../v0.5.md). |
| Delivery | [Tech Spec 0003](../tech-specs/0003-pull-based-object-replication.md) · [Implementation Plan 0003](../plans/0003-pull-based-object-replication.md) |
| Milestone | `storgod` v0.5 |
| Baseline | [`4366552`](https://github.com/rafaelmgr12/storgo/tree/4366552aaa1cc7613d9ac1e93e71cfbdafa9011f) |
| Decision | Adopt destination-initiated reconciliation as the first automatic replication mechanism. |

## What changes for the user

Laptop A stores ten objects while desktop B is offline. The user chooses
which objects to share. When B comes back online and can reach A, it fetches
the missing objects. If B restarts halfway through, it compares the two
sets again and keeps everything it has already stored.

**Both computers must be online and able to reach each other during the
transfer.** A can report “available to copy.” Only B can confirm that it
received and verified the content. Closing the laptop pauses any remaining
work until the next connection. This distinction matters to the
[proposed user experience](../product/vision.md).

## How this changes the roadmap

The [original v0.5 proposal](https://github.com/rafaelmgr12/storgo/blob/4366552aaa1cc7613d9ac1e93e71cfbdafa9011f/docs/ROADMAP.md#v05--automatic-replication)
had the source track deliveries per destination, back off between retries
and report remote confirmation. The accepted design changes those guarantees.

| Question | Accepted behavior for v0.5 |
| --- | --- |
| What persists? | A stores the selected object IDs in SQLite. B keeps its source configuration and the objects it receives on disk. |
| Who retries? | B polls A at startup and waits a fixed interval between subsequent cycles. |
| How does B find missing objects? | B compares the remote catalog with its local store. There is no persistent queue of object and destination pairs. |
| What can each node confirm? | B records the outcome of each cycle locally. A receives no receipt confirming remote storage. |

The [current roadmap](../ROADMAP.md#v05--automatic-replication) tracks
implementation. Automatic replication is unavailable in v0.4.

## Scope and guarantees

The required scenario covers **one explicitly shared collection on A, one
manually configured source on B and one-way replication from A to B** on a
trusted network. Publishing and polling are both off by default. Each node
can take on both roles independently. The milestone requires only one
direction.

```text
B → A   Request the shared catalog
A → B   Return IDs 001, 002 and 003
B       Already holds 001 and a private object 004
B → A   Request 002 and then 003, one at a time
A → B   Send each requested object
B       Verify and store 002 and 003. Keep 001 and 004.
```

The goal is for B to hold every object A shares. B may have additional
objects. B never deletes an object because it disappeared from the catalog
and never automatically republishes an object it received.

The nodes converge eventually if the collection stabilizes, the source
objects are intact, the destination has enough space and write permissions,
and the devices stay connected long enough to complete each transfer.
An interrupted object starts again from the beginning. Completed objects
remain available.

## Proposed Architecture

### Components inside a node

The **Replication Manager** runs inside `storgod` when polling is enabled.
It decides when to poll, which objects to fetch and when to stop a cycle.
The node starts the manager with its configured source and cancels it on
shutdown. A node that only publishes a catalog needs no polling goroutine.

```mermaid
flowchart TD
    N[Node] -->|Start and stop| M[Replication Manager]
    N -->|Serve peer requests| H[P2P request handler]
    M -->|Check presence| S[Object Store]
    M -->|List pages and fetch missing IDs| P[Peer client]
    P -->|Publish verified objects| S
    H -->|Read shared IDs| C[Catalog]
    H -->|Read object bytes| S
    C --> DB[(SQLite)]
    S --> FS[(Filesystem)]
```

The arrows show who calls whom. The manager keeps the current cursor and
cycle counters in memory. The catalog owns the sharing selection in SQLite.
The peer client handles framing and delegates downloads to the existing
fetch path. The object store verifies and publishes the bytes. This keeps
SQL, network framing and file writes outside the manager. The technical
specification will define the Go interfaces and package boundaries.

### One-way replication across two nodes

The source decides what to advertise. The destination initiates both kinds
of request. The arrows below show how IDs and bytes return to B.

```mermaid
flowchart LR
    subgraph A["Source A"]
        C["Catalog in SQLite"] -->|Shared IDs| H[P2P handler]
        SA[Object Store] -->|Object bytes| H
    end
    subgraph B["Destination B"]
        P[Peer client] -->|Catalog pages| M[Replication Manager]
        P -->|Verified publication| SB[Object Store]
    end
    H -->|P2P responses| P
```

For the reverse direction, enable publishing on B and polling on A. Each
direction has its own selection and independent cycle. Receiving an object
does not add it to the receiving node's shared catalog.

### Reconciliation sequence

This example follows one successful cycle. B validates each page before
processing its IDs. Only a missing object triggers a network transfer.

```mermaid
sequenceDiagram
    participant M as Manager B
    participant S as Store B
    participant P as Peer client B
    participant A as Source A
    loop Until the next cursor is null
        M->>P: Request page after current cursor
        P->>A: List shared IDs
        A-->>P: Node ID, up to 256 IDs, next cursor
        P-->>M: Page from expected source
        M->>M: Validate IDs and cursor
        loop Each ID in order
            M->>S: Check local presence
            S-->>M: Present or missing
            alt Present
                M->>M: Skip download
            else Missing
                M->>P: Fetch object by ID
                P->>A: Get object
                A-->>P: Header and object stream
                P->>P: Check source and object IDs
                P->>S: PutVerified
                S-->>P: Published locally
                P-->>M: Fetch completed
            end
        end
    end
    M->>M: Record outcome and wait 30 seconds
```

If the second page fails, B keeps the objects from the first page. The next
cycle starts at page one and skips those objects. This is why the manager
can recover without persisting a cursor or a delivery queue.

## Architecture decisions

### 1. Separate storage from sharing

The [object store](../../internal/store/object_store.go) owns the bytes and
their SHA-256 digests. SQLite tracks only the objects the user explicitly
selected for sharing, with one entry per ID in the local collection.
A file's presence on disk alone never authorizes its advertisement.

1. A stores the object through the existing upload path. Ordinary uploads
   remain local.
2. When the user adds an ID to the collection, A verifies the object and
   enforces the 64 MiB transfer limit.
3. A confirms sharing only after the SQLite transaction commits. Adding the
   same ID again has the same effect as adding it once.

The filesystem and SQLite do not share a transaction. If A stops after
writing the bytes but before the commit, the object stays local. The user
can safely retry the addition. If the commit succeeded but the reply was
lost, the retry creates no duplicate entry.

When A opens the collection, it checks the entries against the store.
Missing or corrupt objects become unavailable and produce a visible error.
Other entries remain available. If A cannot read the catalog, the request
fails. Never rebuild the selection by sharing everything on disk. If the
database is lost, restore the selection from a backup or select the objects
again explicitly.

### 2. Page through the shared catalog

A read-only P2P request returns **up to 256 object IDs per page**. A collection
can span any number of pages. A full page carries about 17 KiB of IDs and
fits in one [1 MiB control frame](../../pkg/p2p/frame.go). The existing
64 MiB limit applies to each object transfer. The destination needs space
for all missing objects across all pages.

For example, if A shares 512 objects and B starts empty, B requests two
pages in the same cycle. B processes the first 256 IDs before requesting
the next 256. Once all 512 objects arrive, another cycle reads both pages
and downloads zero objects.

Use keyset pagination over the indexed object ID in SQLite.

1. B omits `after` on the first request. Later requests pass the last ID
   from the previous page as an exclusive lower bound.
2. A reads the explicitly shared IDs in ascending binary order using
   canonical lowercase SHA-256 hex strings. For subsequent pages the query
   uses `WHERE object_id > ? ORDER BY object_id LIMIT 257`. The first page
   uses the same ordering and limit without the lower bound.
3. A returns its claimed node ID, at most 256 IDs and `next_cursor`. A
   257th row means another page exists. In that case the cursor is the
   **last returned ID**, leaving the extra row for the next page. Otherwise
   the cursor is null, even when the final page has exactly 256 IDs.
   An empty collection returns an empty list and a null cursor.

B configures A's address and expected node ID. Before processing each page,
B checks the source identity, rejects its own ID and requires at most 256
valid IDs in strictly increasing order above the requested cursor. A non-null
cursor must match the last ID of a full page. Reject malformed responses,
repeated or backward cursors and empty pages with a continuation. Treat
an older peer or a peer with publishing disabled as an unavailable catalog.
An empty collection is a successful response.

Each page reflects a single SQLite read. A releases the read transaction
before any object transfer. Inserts ahead of the cursor may appear in this
cycle. Inserts at or behind it are visible on the next full scan if still
shared. Removing an entry between requests never deletes a local copy.
The catalog omits names, paths and addresses of other devices.

**Trust boundary.** The [current protocol](../../internal/node/peer/protocol.go)
lacks peer authentication and TLS. Any client that can reach the catalog
operation can see the published selection. Filtering the catalog also leaves
manual `get` requests for known IDs available. Use test data on a trusted
network only. Keep the service off the public internet.

### 3. Run one reconciliation cycle at a time on B

One goroutine per node runs the first cycle at startup. The proposed initial
delay is **30 seconds after each cycle finishes**. Do not queue missed cycles.
Cancel waits and network operations during shutdown. Apply a deadline to
each call.

1. B starts at the first page on every cycle. Retrieve and validate one
   page at a time. If a page fails, stop the scan and keep completed
   objects. Report an unavailable catalog if the first request fails or
   a partial scan if a later request fails.
2. For each ID, B checks the local store. If the object opens successfully,
   B closes the reader and skips the transfer. Only an explicit object
   absence permits a fetch. Read and permission errors count as local failures.
3. B fetches missing objects sequentially through the existing
   [fetch path](../../internal/node/peer/transfer.go). Each call opens a new
   connection, so the automatic path must also check the node ID in the
   object response before accepting the bytes. The current path already
   checks the object ID and verifies length and content using `PutVerified`.
4. If one object fails, record the failure and continue with the others.
   Stop the cycle on a node identity mismatch or cancellation. Recompute
   missing objects from disk on the next run.
5. After processing a page, immediately follow its non-null cursor. A null
   cursor ends the scan. The 30-second delay applies only between cycles.
   Discard the cursor at the end of the cycle, including after failure.
6. Log a local summary with the outcome, duration and counts of advertised,
   previously present, received and failed objects. Distinguish complete,
   partial and interrupted cycles from an unavailable catalog. Omit IDs,
   paths and addresses.

The presence check avoids reading every stored byte on each poll. It does
not detect silent corruption of an earlier local copy. The summary separates
objects verified during this transfer from those already present. A retry
may repeat network traffic. Local object publication remains idempotent.

## Alternatives and compatibility

A push queue would let A track each destination. That would require
persisting attempts and handling lost acknowledgements. Pull trades the
cost of reading the entire catalog for the ability to reconstruct pending
work without those records. Pagination bounds memory per page, but a stable
nonempty collection of N objects still requires `ceil(N / 256)` catalog
requests and N presence checks per cycle. Measure that cost before
introducing incremental catalogs, notifications or parallel transfers.

Preserve uploads, reads, manual push and fetch, and the existing
[Reconcile operation](../../internal/node/reconcile.go), which still performs
explicit pushes on request. The on-disk object format stays the same.
Disabling publication and polling stops automation and preserves the
catalog and objects. Older binaries can still read objects and perform
manual operations.

## Acceptance criteria

| Scenario | Required result |
| --- | --- |
| Restart and recovery | With B offline, add ten distinct objects to A's collection and keep an eleventh private. Restart A, start B and verify all ten SHA-256 digests on B without a manual replication command. The private object stays off B. |
| Second cycle | Count object requests. The next cycle reads the catalog and downloads zero objects. An object unique to B remains intact. |
| Interrupted transfer | Cut a transfer short and restart B. No partial object becomes visible. On reconnection, B fetches only missing objects. |
| Isolated failure | Force one object to fail. The others arrive. Remove the fault and observe automatic recovery on the next cycle. |
| Catalog consistency | Stop A before and after the commit. Verify that the object stays private before commit and has a single entry after retry. An unreadable database never exposes the whole store. |
| Page boundaries | For 0, 1, 255, 256, 257, 512 and 513 shared objects, expect 1, 1, 1, 1, 2, 2 and 3 catalog requests respectively. Verify each ID appears exactly once in a stable scan. |
| Two full pages | Starting with B empty, replicate 512 objects in one cycle with no delay between pages. Verify all digests. A second cycle reads two pages with zero object downloads. |
| Interrupted scan | Fail the second page request. Report a partial scan. Restart at page one on the next cycle and skip the 256 objects already stored. |
| Concurrent changes | Insert an ID behind the cursor and another ahead of it. Verify that the next full scan finds both if still shared. Removing an entry must never delete a local object. |
| Identity and invalid pages | Switch nodes between pages or before a download. Test 257 IDs in one response, malformed or unordered IDs, duplicates and invalid cursors. Stop without fetching from the invalid page or accepting data from a different node. |
| Lifecycle and compatibility | Simulate a slow cycle and shutdown during both a wait and a download. Confirm that cycles never overlap. Preserve manual operations with automation disabled or an older peer. |

The technical specification should make these scenarios reproducible, using
two real nodes for the main test and a controllable clock for cycle tests.

## Out of scope for v0.5

This milestone excludes persistent delivery queues, worker pools, receipts
at the source, automatic peer discovery, multiple sources per node, replica
policies, corruption repair, automatic deletion, folder sync, versioning,
conflict handling, a graphical interface, intermediary storage and paid
cloud services.
