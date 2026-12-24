# Storgo — System Overview

> **Reference milestone:** v0.4 with the [v0.5 pilot](v0.5.md)
> **Status:** Experimental  
> **Language:** Go  
> **Architecture:** Distributed content-addressed object storage  
> **License:** [MIT](../LICENSE)

## Table of contents

1. [Overview](#1-overview)
2. [Project goals](#2-project-goals)
3. [Core concepts](#3-core-concepts)
4. [System architecture](#4-system-architecture)
5. [Project structure](#5-project-structure)
6. [Internal components](#6-internal-components)
7. [Object storage](#7-object-storage)
8. [P2P communication](#8-p2p-communication)
9. [Workflows](#9-workflows)
10. [HTTP API](#10-http-api)
11. [CLI](#11-cli)
12. [Configuration](#12-configuration)
13. [Observability](#13-observability)
14. [Consistency and reliability guarantees](#14-consistency-and-reliability-guarantees)
15. [Security](#15-security)
16. [Testing and quality](#16-testing-and-quality)
17. [Running locally](#17-running-locally)
18. [Roadmap](#18-roadmap)
19. [Current limitations](#19-current-limitations)
20. [References](#20-references)
21. [Conclusion](#21-conclusion)

## 1. Overview

**Storgo** is an experimental distributed object store written in Go.
It lets you store, retrieve, verify and replicate data across nodes on a
network.

Instead of identifying a file by its name or path, Storgo identifies each
object by its contents. This approach is known as **content-addressable
storage (CAS)**. Storgo uses SHA-256 to compute object IDs and a custom
protocol over TCP to transfer objects between nodes.

Each node has its own local storage and can act as both a client and a
server for other nodes.

**An upload stores the object locally.** Request a manual transfer or
select it on a publisher for [automatic pull](v0.5.md). Only the receiving
node can confirm that a pull has delivered the bytes.

> Use Storgo only on trusted networks. The HTTP and P2P interfaces provide
> no authentication, authorization or TLS. For local development, keep the
> default loopback addresses.

### 1.1. Key features

- Immutable objects identified by SHA-256.
- Local object deduplication.
- Peer-to-peer (P2P) communication and explicit replication between nodes.
- Integrity checks during transfers.
- Persistent node identities.
- HTTP API and command-line interface (CLI).
- Structured JSON logs and Prometheus-compatible metrics.
- Liveness and readiness checks.
- Support for Docker and Docker Compose.

### 1.2. How Storgo works today

You control where Storgo stores and replicates your data. In v0.4, Storgo
does not manage distribution automatically. The API caller selects the
nodes, requests replication and schedules retries after failures.

The [v0.5 pilot](v0.5.md) adds optional automatic pulls. A chooses the
objects to advertise. B retrieves missing copies from A when both are online.

To try manual replication, follow the [two-node walkthrough](#17-running-locally).

## 2. Project goals

Storgo explores how to implement distributed systems concepts in Go.

| Goal | Description |
| --- | --- |
| Distributed storage | Store and distribute data across machines. |
| Content addressing | Identify objects by their bytes, regardless of file name. |
| Integrity | Verify that transferred objects match the expected content. |
| Peer-to-peer communication | Let nodes communicate directly. |
| Replication | Keep copies of objects on different nodes. |
| Fault tolerance | Handle network failures, storage errors and interruptions. |
| Observability | Show node status and operation outcomes. |
| Scalability | Measure costs and evaluate future distribution strategies. |

Storgo explores some of the same problems as IPFS, Amazon S3 and Ceph.
It does not offer equivalent features or guarantees.

## 3. Core concepts

### 3.1. Object

An object is an immutable sequence of bytes. It can hold an image, a
document, a video, a binary file, JSON, text or a backup. Storgo does
not need to understand the format to store the data.

### 3.2. Object ID

An object ID is the lowercase hexadecimal representation of the SHA-256
digest of the object's contents. For example, the bytes of `hello` without
a trailing newline produce this ID:

```text
Content:
hello

Object ID:
2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824
```

The ID is 64 characters long. Different nodes can compute the same ID
independently, without consulting a central catalog.

### 3.3. Content-addressable storage

```text
Traditional file system: /files/document.pdf → content
Storgo:                  SHA256(content)     → content
```

| Operation | Result |
| --- | --- |
| Upload two files with identical contents | The same object ID. |
| Rename a file without changing its contents | The same object ID. |
| Change one byte in a file | In practice, a new object ID. |
| Upload content the node already stores | The node verifies and reuses the existing object. |

Keep the ID returned by the upload. The current API cannot look up an
object by its original file name.

### 3.4. Node

A node is an independent instance of Storgo. Each node has its own
identity, data directory, local storage, HTTP server, TCP listener for
P2P communication and operational metrics. It can send and receive objects.

### 3.5. Peer

A peer is another node that the local node communicates with. In the
current implementation, you specify each destination's TCP address
explicitly:

```text
127.0.0.1:7000
127.0.0.1:7001
node-b:7000
```

### 3.6. Replica

A replica is a copy of an object stored on another node.

```text
Node A ─── Object X
Node B ─── Object X
Node C ─── Object X
```

In this example, there are three copies of the same object. If one node goes
offline, Storgo does not automatically create another copy to maintain that
total.

## 4. System architecture

Nodes transfer objects directly without a central coordinator. All nodes
have the same capabilities and can initiate or receive transfers.

### 4.1. High-level architecture

```mermaid
flowchart TB
    Client[Application / CLI]

    subgraph NodeA["Node A"]
        HTTPA[HTTP API]
        CoreA[Node]
        StoreA[(Object Storage)]
        P2PA[P2P TCP]
        MetricsA[Observability]

        HTTPA --> CoreA
        CoreA --> StoreA
        CoreA <--> P2PA
        HTTPA --> MetricsA
    end

    subgraph NodeB["Node B"]
        HTTPB[HTTP API]
        CoreB[Node]
        StoreB[(Object Storage)]
        P2PB[P2P TCP]

        HTTPB --> CoreB
        CoreB --> StoreB
        CoreB <--> P2PB
    end

    subgraph NodeC["Node C"]
        HTTPC[HTTP API]
        CoreC[Node]
        StoreC[(Object Storage)]
        P2PC[P2P TCP]

        HTTPC --> CoreC
        CoreC --> StoreC
        CoreC <--> P2PC
    end

    Client -->|HTTP| HTTPA
    Client -->|HTTP| HTTPB
    Client -->|HTTP| HTTPC

    P2PA <-->|TCP| P2PB
    P2PB <-->|TCP| P2PC
    P2PA <-->|TCP| P2PC
```

The P2P links show possible communication paths, not persistent sessions
that nodes establish automatically. All nodes offer the same observability
features, shown only on node A for clarity.

### 4.2. Architectural layers

| Layer | Responsibility |
| --- | --- |
| Interface | Provide the CLI and HTTP API. |
| Application | Coordinate node operations. |
| Protocol | Define messages and object transfers. |
| Transport | Manage TCP connections throughout their lifetime. |
| Storage | Persist, retrieve and verify objects. |
| Observability | Record logs and metrics and report operational status. |

### 4.3. Internal architecture of a node

```mermaid
flowchart TD
    CLI[CLI]
    App[External Application]
    HTTPClient[HTTP Client]
    API[HTTP API]
    Node[Node]
    Identity[Identity]
    Transfer[internal/node/peer]
    Adapter[internal/node/pull]
    Manager[internal/replication]
    Catalog[internal/catalog]
    Reconcile[Reconciliation]
    Store[Object Store]
    PeerConn[internal/peerconn]
    Protocol[pkg/p2p]
    Disk[(File System)]
    Remote[Remote Peer]
    Obs[Logs and Metrics]

    CLI --> HTTPClient
    HTTPClient --> API
    App --> API
    API --> Node
    API --> Obs
    Node --> Identity
    Node --> Store
    Node --> Transfer
    Node --> Reconcile
    Reconcile --> Transfer
    Node -->|publish| Catalog
    Catalog --> Disk
    Node -->|start| Manager
    Manager -->|List, Fetch, Has| Adapter
    Adapter -->|Has| Store
    Adapter -->|List, Fetch| Transfer
    Transfer -->|List| Catalog
    Transfer --> Store
    Transfer --> Protocol
    Transfer --> PeerConn
    PeerConn <--> Remote
    Store --> Disk
    Identity --> Disk
```

Storage handles data integrity. The protocol defines how nodes exchange
objects. The transport manages network connections. This separation lets
developers change connection management without changing how the store
publishes objects on disk.

## 5. Project structure

```text
storgo/
├── cmd/
│   ├── storgo/
│   │   └── main.go
│   └── storgod/
│       ├── main.go
│       ├── client.go
│       └── serve.go
├── config/
│   └── config.go
├── internal/
│   ├── catalog/
│   │   ├── catalogdb/
│   │   └── migrations/
│   ├── cryptoutil/
│   ├── httpapi/
│   ├── httpclient/
│   ├── legacy/
│   │   └── store/
│   ├── node/
│   │   ├── peer/
│   │   └── pull/
│   ├── peerconn/
│   ├── replication/
│   ├── server/
│   └── store/
├── pkg/
│   └── p2p/
├── docs/
│   ├── benchmarks/
│   ├── plans/
│   ├── rfcs/
│   └── tech-specs/
├── Dockerfile
├── compose.yaml
├── compose.pull.yaml
├── scripts/
├── Makefile
├── go.mod
└── README.md
```

### 5.1. Directory responsibilities

| Directory | Responsibility |
| --- | --- |
| [cmd/storgod/](../cmd/storgod/) | Entry point for the current service and CLI. |
| [cmd/storgo/](../cmd/storgo/) | Original experimental implementation. |
| [internal/node/](../internal/node/) | Coordination of node operations. |
| [internal/node/peer/](../internal/node/peer/) | Object messages, remote page validation and verified transfers. |
| [internal/node/pull/](../internal/node/pull/) | Source configuration, local presence checks and error translation. |
| [internal/replication/](../internal/replication/) | Sequential scans, scheduling and cycle logs. |
| [internal/catalog/](../internal/catalog/) | Explicit selection, SQLite migrations and sqlc queries. |
| [internal/legacy/store/](../internal/legacy/store/) | Key-based storage for the legacy server. |
| [internal/store/](../internal/store/) | Object storage and integrity. |
| [internal/httpapi/](../internal/httpapi/) | HTTP server, endpoints and observability. |
| [internal/httpclient/](../internal/httpclient/) | HTTP client used by the CLI. |
| [internal/peerconn/](../internal/peerconn/) | TCP connection management. |
| [pkg/p2p/](../pkg/p2p/) | P2P framing and legacy transport components. |
| [internal/server/](../internal/server/) | Legacy experimental server. |
| [internal/cryptoutil/](../internal/cryptoutil/) | Cryptographic utilities for the legacy implementation. |
| [config/](../config/) | Configuration for the legacy experiment. |
| [docs/](./) | Technical documentation and planning. |

### 5.2. Current and legacy implementations

The repository contains two generations of the application.

| Feature | `storgo` | `storgod` |
| --- | --- | --- |
| Status | Legacy | Current implementation |
| Data identification | Caller-supplied key | SHA-256 of the content |
| Configuration | YAML/Viper | Flags and environment variables |
| Execution | Experimental demo | Standalone service |
| HTTP API | No | Yes |
| Operational CLI | No | Yes |
| Current observability features | No | Yes |
| Current verified transfers | No | Yes |

**Active development focuses on [cmd/storgod/](../cmd/storgod/).** Use
`make serve` to run the current service. The `make run` command starts the
legacy experiment, which uses different storage and communication models.
Storgo does not automatically migrate legacy data to the current model.

## 6. Internal components

### 6.1. Entry point

[main.go](../cmd/storgod/main.go) parses commands, sets up the application
context, handles shutdown signals and reports failures through the process
exit status. The same binary can run as a [server](../cmd/storgod/serve.go)
or an [HTTP client](../cmd/storgod/client.go).

```text
storgod serve
storgod put
storgod get
storgod replicate
storgod fetch
storgod share
storgod unshare
```

### 6.2. Node

The [Node](../internal/node/node.go) coordinates application operations
and connects local storage to the distributed features.

| Operation | Responsibility |
| --- | --- |
| `New` | Initialize the node and start the P2P listener. |
| `NewWithOptions` | Start the configured publisher or puller, or both. |
| `SetShared` | Change the local selection. |
| `Put` | Store an object locally. |
| `Get` | Retrieve a local object. |
| `PeerID` | Request the identity a peer claims. |
| `Replicate` | Push an object to another node. |
| `Fetch` | Pull an object from another node. |
| `Reconcile` | Replicate an object to a list of peers. |
| `Ready` | Check local availability. |
| `ReplicationStats` | Read replication statistics. |
| `Close` | Cancel pull, drain the listener, wait for pull and close the catalog after pending changes. |

### 6.3. Identity

On first startup, [identity.go](../internal/node/identity.go) generates a
random 32-byte identifier and encodes it as 64 hexadecimal characters.
The node saves this identity to disk and reuses it across restarts.

```text
Node A
    ID: a78c4d...
    Address: 127.0.0.1:7000

Node B
    ID: f83b21...
    Address: 127.0.0.1:7001
```

- **Node ID:** identifies a node but does not authenticate the peer.
- **Object ID:** identifies content.
- **Peer address:** tells the caller how to reach a node.

### 6.4. Object store

The [ObjectStore](../internal/store/object_store.go) computes hashes, writes
data to disk, deduplicates content and verifies object integrity. It also
manages temporary files so readers never see incomplete objects at their
final paths. It does not need to know how HTTP or TCP works.

### 6.5. Transfer

The [transfer component](../internal/node/peer/transfer.go) coordinates sending
and receiving objects, validates headers, enforces size limits, processes
acknowledgements and delegates storage to the verified object store.

The `peer.Store` interface requires two operations.

- `OpenVerified`: open and verify an object before sending it.
- `PutVerified`: verify incoming data before publishing it.

The [local store](../internal/store/object_store.go) implements both operations.

### 6.6. Peer connections

The [peerconn package](../internal/peerconn/) manages the lifetime of TCP
connections. The [listener](../internal/peerconn/listener.go) accepts
connections, limits concurrency and waits for inbound operations to finish.
The [outbound connection code](../internal/peerconn/outbound.go) establishes
connections, sets deadlines and closes sockets on cancellation.

### 6.7. Reconciliation

[Reconciliation](../internal/node/reconcile.go) lets you request that a node
send a local object to a list of peers.

```text
Object X
    ├── Node B → Success
    ├── Node C → Failure
    └── Node D → Success
```

The node processes peers sequentially in the order you supply. It tries
each distinct address once and collects errors without skipping subsequent
peers. Cancellation stops further attempts.

Reconciliation does not compare catalogs or run continuously in the
background. Each call requests a new round of pushes for the specified
object.

The [optional pull service](v0.5.md) runs independently. The
[manager](../internal/replication/manager.go) starts a scan immediately and
waits 30 seconds after each cycle. The [adapter](../internal/node/pull/adapter.go)
checks local presence and calls the peer protocol. The protocol validates
the expected identity on each page and download. A publisher exposes only
a `CatalogReader` to the protocol. The node owns selection changes and
counts only outgoing pushes in its replication counters.

## 7. Object storage

### 7.1. On-disk layout

Each node has its own storage directory. The IDs below are abbreviated
for readability.

```text
storgo-data/
├── node-id
├── catalog.db  (created on publisher startup)
└── storage/
    └── objects/
        ├── 2c/
        │   └── 2cf24dba...
        ├── a7/
        │   └── a78c4d12...
        └── f8/
            └── f83b21cd...
```

The store uses the first two characters of the ID to spread objects
across subdirectories rather than keeping all files in one directory.

```text
storage/objects/{id[:2]}/{id}
```

Preserve the entire data directory when [backing up a node](v0.5.md#backup-and-restore).
The SQLite catalog records selection and availability. The bytes live in
`storage/`. Disabling publication leaves the catalog on disk.

### 7.2. Write path

The store does not write directly to the object's final path.

```mermaid
flowchart TD
    A[Receive content] --> B[Create a temporary file]
    B --> C[Write bytes and compute SHA-256]
    C --> D{Verified transfer?}
    D -->|Yes| E{Do the hash and size match?}
    D -->|No| F[Sync the file]
    E -->|Yes| F
    E -->|No| G[Discard the temporary file and return an error]
    F --> H[Try to publish using a hard link]
    H --> I{Does the object already exist?}
    I -->|Yes| J[Verify the existing object]
    I -->|No| K[Sync directories]
    J -->|Valid| K
    J -->|Invalid| L[Return an integrity error]
    K --> M[Remove the temporary file]
    M --> N[Complete publication]
```

The store streams writes and computes the hash as it writes the bytes.
It does not need to load the entire object into memory.

### 7.3. Atomic publication

To publish an object, the store creates a *hard link* to the completed
temporary file. Readers therefore never see a partially written object at
the final path. The store also syncs the file and the relevant directories.

These guarantees depend on operating system and filesystem support for
hard links and directory syncing. Abrupt termination can leave temporary
files behind. Run cleanup only when no process is writing to the same
storage directory.

### 7.4. Deduplication

When a node already stores the same content, it verifies the existing
object instead of replacing it.

```text
Upload A ─┐
          ├── SHA256: abc123... ── One published copy
Upload B ─┘
```

If the existing object is corrupt, the operation returns an integrity
error. The store does not automatically overwrite that copy.

### 7.5. Storage operations

| Operation | Behavior |
| --- | --- |
| `Put` | Store content and compute its ID. |
| `Get` | Open an object for reading without recomputing its hash. |
| `Verify` | Recompute the hash and check integrity. |
| `OpenVerified` | Verify the object, rewind the same file handle and return the reader and size. |
| `PutVerified` | Read the declared number of bytes and check the expected hash before publication. |
| `Cleanup` | Remove abandoned temporary files when there are no concurrent writes. |

**Ordinary reads do not recompute SHA-256.** P2P transfers use the verified
operations.

## 8. P2P communication

Storgo uses a custom protocol over TCP. Each connection carries one request
and its response.

### 8.1. Protocol structure

[frame.go](../pkg/p2p/frame.go) defines the control frame format.

```text
┌─────────────┬────────────────┬──────────────────────┐
│ Version     │ Payload Length │ Control Payload      │
│ 1 byte      │ 4 bytes        │ JSON                 │
└─────────────┴────────────────┴──────────────────────┘
```

| Field | Description |
| --- | --- |
| Version | Frame format version. |
| Payload Length | Length of the control message in big-endian byte order. |
| Control Payload | JSON control message. |

During an object transfer, the object bytes immediately follow the
control frame. The JSON message carries the object size, not the
frame's length field.

```text
[Frame Header][JSON Control Message][Object Bytes]
```

### 8.2. Message types

[protocol.go](../internal/node/peer/protocol.go) defines the messages and
[transfer.go](../internal/node/peer/transfer.go) handles them.

| Message | Purpose |
| --- | --- |
| `hello` | Request the identity a peer claims. |
| `put` | Ask a peer to store an object. |
| `get` | Request an object from a peer. |
| `catalog` / `catalog_page` | Request or return [up to 256 selected IDs per page](../internal/node/peer/catalog.go). |
| `object` | Announce that object bytes follow. |
| `ok` | Acknowledge an operation. |
| `error` | Report a failure. |

Example message:

```json
{
  "type": "put",
  "node_id": "<node-id>",
  "id": "<object-id>",
  "size": 1024
}
```

### 8.3. Operational limits

| Setting | Current value |
| --- | ---: |
| Frame version | 1 |
| Control frame payload | 1 MiB |
| Object transferred over P2P | 64 MiB |
| HTTP upload | 64 MiB |
| Concurrent inbound P2P connections per node | 32 |
| Addresses per HTTP reconciliation request | 1 to 32 |
| Inbound connection deadline, measured from acceptance | 30 seconds |
| Time allowed to establish a transfer connection | 30 seconds |
| Outbound transfer I/O deadline after connecting | 30 seconds |
| Default HTTP client timeout | 2 minutes |
| Graceful HTTP server shutdown | 5 seconds |

An earlier deadline in the caller's context takes precedence. A `hello`
request has a single 30-second budget for connecting and exchanging
messages. Network deadlines do not interrupt local disk operations.

When all inbound slots are busy, the node immediately closes new
connections before reading a header.

## 9. Workflows

### 9.1. Upload — Put

An upload stores an object on the node that receives the request.

```mermaid
sequenceDiagram
    actor Client
    participant API as HTTP API
    participant Node
    participant Store as Object Store
    participant Disk as File System

    Client->>API: POST /objects
    API->>Node: Put(content)
    Node->>Store: Put(reader)
    Store->>Disk: Create temporary file
    Store->>Store: Compute SHA-256
    Store->>Disk: Sync and publish
    Disk-->>Store: Success
    Store-->>Node: Object ID
    Node-->>API: Object ID
    API-->>Client: 201 Created
```

**Result:** the object is available locally. No replication happens
automatically.

For [automatic replication](v0.5.md#from-upload-to-receipt), select the ID
with `storgod share ID` or an empty `PUT /catalog/{id}` on A. B polls one
source and skips IDs already present.

### 9.2. Download — Get

```mermaid
sequenceDiagram
    actor Client
    participant API as HTTP API
    participant Node
    participant Store as Object Store

    Client->>API: GET /objects/{id}
    API->>Node: Get(id)
    Node->>Store: Get(id)
    Store-->>Node: Reader
    Node-->>API: Reader
    API-->>Client: Object bytes
```

If the object is not available locally, the API returns `404 Not Found`.
The node does not automatically query other peers.

### 9.3. Replication — Push

Replication sends an existing object to another node.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant SA as Storage A
    participant B as Node B
    participant SB as Storage B

    Client->>A: Replicate(id, Node B)
    A->>SA: OpenVerified(id)
    SA-->>A: Reader + Size
    A->>B: put header
    A->>B: Object bytes
    B->>SB: PutVerified(id, size, data)
    SB->>SB: Verify size and SHA-256
    SB->>SB: Publish object
    SB-->>B: Success
    B-->>A: ok + Object ID
    A-->>Client: 200 OK
```

The source node reports success only after receiving an acknowledgement
with the expected object ID.

### 9.4. Remote retrieval — Fetch

Fetch pulls an object from another node and stores it locally. Unlike
a download, it does not return the object bytes to the HTTP client.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant B as Node B
    participant SB as Storage B
    participant SA as Storage A

    Client->>A: Fetch(id, Node B)
    A->>B: get object
    B->>SB: OpenVerified(id)
    SB-->>B: Reader + Size
    B-->>A: object header
    B-->>A: Object bytes
    A->>SA: PutVerified(id, size, data)
    SA->>SA: Verify and publish
    SA-->>A: Success
    A-->>Client: 200 OK
```

### 9.5. Reconciliation

Reconciliation lets you request replication to multiple destinations.

```mermaid
sequenceDiagram
    actor Client
    participant A as Node A
    participant B as Node B
    participant C as Node C
    participant D as Node D

    Client->>A: Reconcile(id, B, C, D)
    A->>B: Replicate
    B-->>A: OK
    A->>C: Replicate
    C--xA: Connection failure
    A->>D: Replicate
    D-->>A: OK
    A-->>Client: 502 Bad Gateway
```

Even though the API returns `502`, nodes B and D may hold valid copies.
Storgo does not roll back completed transfers across nodes. Retrying the
same ID is safe when the existing copies are valid.

## 10. HTTP API

[handler.go](../internal/httpapi/handler.go) and
[observability.go](../internal/httpapi/observability.go) implement the routes.

The [selection handler](../internal/httpapi/catalog.go) returns 404 when
publication is disabled. Metrics use the same route mapping as the API.

### 10.1. Available endpoints

| Method | Endpoint | Description |
| --- | --- | --- |
| `GET` | `/health` | Check whether the process is alive. |
| `GET` | `/ready` | Check local node readiness. |
| `GET` | `/metrics` | Read Prometheus metrics. |
| `POST` | `/objects` | Store the bytes in the request body. |
| `GET` | `/objects/{id}` | Retrieve the bytes of a local object. |
| `PUT` | `/catalog/{id}` | Advertise an existing object. |
| `DELETE` | `/catalog/{id}` | Remove the selection and preserve stored bytes. |
| `POST` | `/replicate/{id}?peer=host:port` | Push an object to a peer. |
| `POST` | `/fetch/{id}?peer=host:port` | Pull an object from a peer. |
| `POST` | `/reconcile/{id}` | Replicate to the peers listed in the JSON body. |

### 10.2. Upload an object

```bash
curl -X POST \
  --data-binary @document.pdf \
  http://127.0.0.1:8080/objects
```

Response — `201 Created`:

```json
{
  "id": "<sha256>"
}
```

For the following examples, set `ID` to the 64-character value returned
by the upload.

### 10.3. Download an object

```bash
curl -f "http://127.0.0.1:8080/objects/$ID" \
  -o copy.pdf
```

### 10.4. Replicate an object

```bash
curl -X POST \
  "http://127.0.0.1:8080/replicate/$ID?peer=127.0.0.1:7001"
```

### 10.5. Fetch a remote object

```bash
curl -X POST \
  "http://127.0.0.1:8080/fetch/$ID?peer=127.0.0.1:7001"
```

### 10.6. Reconcile replicas

```bash
curl -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "peers": [
      "127.0.0.1:7001",
      "127.0.0.1:7002"
    ]
  }' \
  "http://127.0.0.1:8080/reconcile/$ID"
```

### 10.7. Response codes

| Status | Meaning |
| --- | --- |
| `200 OK` | The operation completed successfully. |
| `201 Created` | The node stored the object locally. |
| `400 Bad Request` | Examples include an invalid ID on a read, a missing peer or an invalid peer list. |
| `404 Not Found` | The local object or route was not found. |
| `405 Method Not Allowed` | The route with an object ID does not support the requested method. |
| `409 Conflict` | The object failed integrity verification during selection. |
| `413 Payload Too Large` | The upload or selected object exceeds 64 MiB. |
| `500 Internal Server Error` | An internal read or storage operation failed. |
| `502 Bad Gateway` | A peer operation failed, possibly only in part. |
| `503 Service Unavailable` | Readiness failed or catalog storage is unavailable. |

API error responses use this format:

```json
{
  "error": "object not found"
}
```

## 11. CLI

The CLI acts as an HTTP API client. It does not access the node's storage
directly.

```text
CLI → HTTP Client → HTTP API → Node → Object Store
```

The [Makefile](../Makefile) provides shortcuts for common operations.

| Command | Description |
| --- | --- |
| `make serve` | Start a node. |
| `make up-replication` | Enable A as publisher and B as puller in Compose. |
| `make put` | Upload an object. |
| `make get` | Download an object. |
| `make replicate` | Push an object to a peer. |
| `make fetch` | Pull a remote object into the local store. |
| `make reconcile` | Replicate to multiple peers. |
| `make health` | Check process liveness. |
| `make ready` | Check local readiness. |
| `make metrics` | Read metrics. |
| `make help` | List available commands. |

The reconciliation, health, readiness and metrics targets use `curl`.
The `put`, `get`, `replicate`, `fetch`, `share` and `unshare` commands use the
[Go client](../internal/httpclient/client.go). When invoking the binary
directly, put flags before the file path or ID. The `get` command writes
the object bytes to standard output.

## 12. Configuration

The current service accepts command-line flags and environment variables.

### 12.1. Environment variables

| Variable | Flag | Default | Description |
| --- | --- | --- | --- |
| `STORGO_DATA_DIR` | `-data` | `./storgo-data` | Persistent data directory. |
| `STORGO_HTTP_ADDR` | `-http` | `127.0.0.1:8080` | HTTP listen address. |
| `STORGO_P2P_ADDR` | `-p2p` | `127.0.0.1:7000` | P2P TCP listen address. |
| `STORGO_PUBLISH_CATALOG` | `-publish-catalog` | `false` | Enable catalog publication and selection. |
| `STORGO_PULL_FROM` | `-pull-from` | Empty | Source P2P host and port. |
| `STORGO_PULL_ID` | `-pull-id` | Empty | Expected source node ID. |
| `STORGO_API_URL` | `-api` | `http://127.0.0.1:8080` | API URL used by the client. |

Set both pull values together. The expected ID must be a different node's
64-character lowercase hex ID. Publication and pull are independent.
Supply the same settings on restart.

### 12.2. Configuration precedence

```text
Command-line flags
        ↓
Environment variables
        ↓
Default values
```

Each running node needs its own data directory and available listen
addresses. When using Make, you can override the corresponding settings
with `DATA`, `HTTP`, `P2P` and `API`.

[config.yaml](../config.yaml) belongs to the legacy implementation and
does not configure the current service.

## 13. Observability

The v0.4 milestone brought together the observability features, implemented
primarily in [observability.go](../internal/httpapi/observability.go).

### 13.1. Structured logs

The server uses `log/slog` to write one JSON record per HTTP request to
standard error. Example:

```json
{
  "level": "INFO",
  "msg": "http request",
  "method": "POST",
  "route": "/objects",
  "status": 201,
  "duration_ms": 15
}
```

HTTP request logs omit object IDs, object contents, peer addresses and
query parameters.

### 13.2. Health check

```http
GET /health
```

```json
{
  "status": "ok",
  "node_id": "<node-id>"
}
```

This response indicates that the process is responding.

### 13.3. Readiness check

```http
GET /ready
```

```json
{
  "status": "ready"
}
```

This checks that the node is open, the P2P listener is still accepting
connections and the data directory is available. It does not check peer
availability or guarantee that a future write will succeed.

### 13.4. Prometheus metrics

The `GET /metrics` endpoint exposes two counter families.

#### HTTP requests

```prometheus
storgo_http_requests_total{method="POST",route="/objects",status="2xx"} 150
```

This counter tracks HTTP requests by method, route and response status class.

#### Replication attempts

```prometheus
storgo_replication_attempts_total{outcome="success"} 100
storgo_replication_attempts_total{outcome="failure"} 5
```

This counter tracks completed outbound push attempts on the source node.
It excludes `fetch` operations and incoming pushes.

One HTTP reconciliation request can generate several replication attempts.
For example, a single `502` response can represent one successful push and
one failed push. Both counter families live in memory and reset to zero
when the process restarts.

### 13.5. Automatic pull

Inspect [`pull_cycle` on B](v0.5.md#reading-a-pull-cycle). `received` counts
new copies, `present` counts existing objects and `first_error` helps diagnose
failures. A healthy local node can still report an unavailable source.
The push counters exclude pulls.

## 14. Consistency and reliability guarantees

The current model prioritizes integrity and local publication of complete
objects. Storgo does not implement distributed consensus or transactions
across nodes.

| Guarantee | Status |
| --- | --- |
| Immutability through the object API | Implemented |
| Content addressing | Implemented |
| Local deduplication | Implemented |
| Atomic local publication | Implemented on compatible filesystems |
| Verification before sending over P2P | Implemented |
| Verification before publishing received objects | Implemented |
| Persistence across restarts | Implemented and tested |
| Replication acknowledgement | A push receives an acknowledgement. Pull receipt is visible only on B. |
| Safe replication retries for valid copies | Implemented |
| Partial failure handling | Implemented |
| Automatic replication | Optional v0.5 pilot for selected objects from one source. |
| Distributed consensus | Not implemented |
| Automatic replica repair | Not implemented |
| Global consistency across nodes | Not guaranteed |

### 14.1. Failure behavior

| Scenario | Expected behavior |
| --- | --- |
| Interrupted transfer | The store does not publish the incomplete object. |
| Incoming hash mismatch | The store rejects publication. |
| Duplicate object | Duplicate writes verify the existing copy. Pull scans check presence only. |
| Unavailable peer | Manual operations return an error. Automatic pull retries in a later cycle. |
| Lost acknowledgement | The destination may already have a valid copy. |
| Partial reconciliation failure | Completed copies remain in place. |
| Process restart | The node reuses its identity and published objects. |
| Corrupt existing object | Verification returns an error without automatically replacing the object. |

A late sync or cleanup failure can occur after the store has published a
complete object. An error response therefore does not necessarily mean the
object is missing.

The [abrupt restart test](../internal/node/restart_test.go) kills the
receiving process after the sender gets an acknowledgement. It checks the
object bytes, digest and node identity after reopening the data directory.
This scenario does not simulate power loss or hardware failure.

## 15. Security

> **Run the current version of Storgo only on trusted networks.**

SHA-256 identifies content and lets you verify its integrity. It does not
provide confidentiality or authentication. An HTTP client can specify
the address the node will try to connect to.

**Catalog membership controls discovery.** Anyone with access to A's HTTP
API can change the selection when publishing is enabled. Peers who know
an ID can fetch the object even after `unshare`.

### 15.1. Current status

| Feature | Status |
| --- | --- |
| SHA-256 integrity checks | Implemented |
| Object ID validation | Implemented |
| Upload and transfer size limits | Implemented |
| Inbound P2P connection limits | Implemented |
| Timeouts and deadlines | Implemented |
| HTTP authentication | Not implemented |
| Peer authentication | Not implemented |
| Authorization | Not implemented |
| Server-side TLS | Not implemented |
| Encryption at rest in the current service | Not implemented |
| Restrictions on client-supplied P2P destinations | Not implemented |

The [roadmap](./ROADMAP.md#security-before-untrusted-deployment) describes
the work needed before exposing the service to untrusted clients.

## 16. Testing and quality

The project tests storage, networking, HTTP and the node lifecycle.

### 16.1. Key scenarios

- [Concurrent writes, deduplication and integrity](../internal/store/object_store_test.go).
- [Verified publication](../internal/store/verified_test.go) and [disk write failures](../internal/store/write_failure_test.go).
- [Inbound shutdown](../internal/node/node_test.go) and [outbound cancellation](../internal/node/hello_test.go).
- [Empty objects, the 64 MiB limit and lost acknowledgements](../internal/node/transfer_test.go).
- [Unavailable peers and partial reconciliation failures](../internal/node/reconcile_test.go).
- [Abrupt restarts](../internal/node/restart_test.go).
- [Cross-version compatibility](../cmd/storgod/compatibility_test.go).
- [Request and replication metrics](../internal/httpapi/observability_test.go).
- [Automatic pull after an outage](../internal/node/pull_test.go) and [pagination and interrupted scans](../internal/node/pull_integration_test.go).

### 16.2. Validation commands

| Command | Purpose |
| --- | --- |
| `make docker-e2e-replication` | Test automatic recovery in isolated containers. |
| `make test` | Run the automated tests. |
| `make race` | Run the tests with the race detector. |
| `make vet` | Run static checks. |
| `make coverage` | Generate a coverage report. |
| `make check` | Run vet, the normal and race test suites, and the build. |

The cross-version compatibility matrix requires explicit paths to two
binaries, as described in the [validation report](./benchmarks/0001-verified-object-transfers.md).

### 16.3. Benchmarks

```bash
make bench
make bench-store
make bench-node
```

The project measures storage and replication performance. The
[benchmark report](./benchmarks/0001-verified-object-transfers.md)
records earlier measurements using 1 MiB objects and loopback transfers.

Sample results for the candidate revision on macOS:

| Operation | Median throughput |
| --- | ---: |
| Write a new object | 88.66 MB/s |
| Write a duplicate object | 127.48 MB/s |
| First publication through replication | 75.66 MB/s |
| Repeated reconciliation | 115.69 MB/s |

These measurements apply to specific environments and revisions.
They are not production performance guarantees.

### 16.4. Continuous integration

The project uses [GitHub Actions](../.github/workflows/go-build-test.yml).
The pipeline downloads dependencies, runs the tests with and without the
race detector and builds the project on Linux and macOS.

## 17. Running locally

### 17.1. Prerequisites

- Go
- GNU Make
- curl
- Docker and Docker Compose (optional)

Run the commands from the repository root. This walkthrough assumes
the default settings and uses three terminals.

### 17.2. Start the first node

In the first terminal:

```bash
make serve
```

```text
Node A
HTTP: 127.0.0.1:8080
P2P:  127.0.0.1:7000
Data: ./storgo-data
```

### 17.3. Start the second node

In the second terminal:

```bash
make serve \
  DATA=./storgo-data-b \
  HTTP=127.0.0.1:8081 \
  P2P=127.0.0.1:7001
```

```text
Node B
HTTP: 127.0.0.1:8081
P2P:  127.0.0.1:7001
Data: ./storgo-data-b
```

### 17.4. Check availability

In the third terminal, check both nodes:

```bash
make health
make ready
make ready API=http://127.0.0.1:8081
```

### 17.5. Store an object

```bash
make put FILE=README.md
```

Replace the placeholder below with the `id` from the JSON response,
without the `<` and `>` characters.

```bash
ID="<object-id>"
```

### 17.6. Replicate to the second node

```bash
make replicate \
  ID="$ID" \
  PEER=127.0.0.1:7001
```

The client sends the HTTP request to node A. Node A then opens a TCP
connection to node B's P2P port.

### 17.7. Retrieve the object from the second node

```bash
make get \
  API=http://127.0.0.1:8081 \
  ID="$ID" > copy.txt
```

### 17.8. Verify the result

```bash
cmp README.md copy.txt
```

If the files are identical, `cmp` prints nothing and exits successfully.
Stop each server with `Ctrl+C`. The data remains in each node's directory.

### 17.9. Docker Compose

The setup in [compose.yaml](../compose.yaml) starts two nodes with separate
volumes. Before using it, stop the local servers from the previous example
to free ports 8080 and 8081.

```bash
make up
```

```mermaid
flowchart LR
    Client[Host Machine]

    subgraph Docker[Docker Compose Network]
        A[Node A]
        B[Node B]
        VA[(Volume A)]
        VB[(Volume B)]
        A --> VA
        B --> VB
        A <-->|TCP 7000| B
    end

    Client -->|HTTP 8080| A
    Client -->|HTTP 8081| B
```

| Service | HTTP on the host | Internal P2P address |
| --- | --- | --- |
| Node A | `127.0.0.1:8080` | `node-a:7000` |
| Node B | `127.0.0.1:8081` | `node-b:7000` |

Compose volumes are separate from the directories used in the local
walkthrough. Upload the file to node A in Compose and use the returned ID:

```bash
make put FILE=README.md
ID="<object-id>"
make replicate ID="$ID" PEER=node-b:7000
```

Node A resolves `node-b` inside the Compose network. To inspect the
containers, follow the logs and shut down the environment:

```bash
make ps
make logs
# Press Ctrl+C to stop following the logs.
make down
```

The default shutdown preserves the volumes and their data.

For the [automatic workflow](docker.md#automatic-replication-with-rest-client),
run `make up-replication` and open [replication.http](replication.http).
Both Compose modes share the same volumes. `make up` restores manual mode.

## 18. Roadmap

The [roadmap](./ROADMAP.md) organizes development into engineering
milestones. These do not necessarily correspond to published releases.

| Version | Milestone | Status |
| --- | --- | --- |
| v0.1 | Local Storage | Implemented |
| v0.2 | Distributed Storage | Implemented |
| v0.3 | Developer Experience | Implemented |
| v0.4 | Reliability and Observability | Implemented |
| RFC 0002 | Reusable Peer Messaging | Selected for a prototype |
| v0.5 | [Automatic Replication](v0.5.md) | Under verification |
| v0.6 | One-way Folder Sync | Proposed |

### 18.1. v0.1 — Local Storage

- Content-addressed storage and SHA-256 object IDs.
- Immutability, deduplication and integrity checks.
- Atomic local publication.

### 18.2. v0.2 — Distributed Storage

- Persistent node identity.
- TCP communication and the P2P protocol.
- Replication, remote retrieval and verified transfers.

### 18.3. v0.3 — Developer Experience

- CLI, HTTP API and configuration.
- Docker and Docker Compose.
- Automation through Makefile targets.

### 18.4. v0.4 — Reliability and Observability

- Structured logs and Prometheus metrics.
- Liveness and readiness checks.
- Explicit reconciliation and failure handling.
- Benchmarks and recovery tests.

### 18.5. RFC 0002 — Peer Messaging

The next experiment proposes turning part of the P2P infrastructure into
a library that other Go applications can reuse.

The goal is to let two programs exchange messages directly without
depending on object storage, HTTP, an identity file or a Storgo-specific
server.

The proposed public API is not yet available. See
[RFC 0002 — Peer Messaging](./rfcs/0002-peer-messaging.md).

### 18.6. v0.5 — Automatic Replication

[RFC 0003 — Pull-based object replication](rfcs/0003-pull-based-object-replication.md) ·
[Tech Spec 0003](tech-specs/0003-pull-based-object-replication.md) ·
[Implementation Plan 0003](plans/0003-pull-based-object-replication.md)

```mermaid
flowchart TD
    Start[Start on B] --> Page[Request catalog page from A]
    Page -->|Valid page| Check[Check local objects]
    Check --> Pull[Fetch missing objects in order]
    Pull --> More{Next cursor?}
    More -->|Yes| Page
    More -->|No| Wait[Wait 30 seconds]
    Page -->|Unavailable| Wait
    Wait --> Start
```

### 18.7. v0.6 — One-way Folder Sync

Tie each object to a relative path and source revision. Confirm the file
only after it appears in the destination folder. Preserve conflicting
edits and keep deletions local. See the [product vision](product/vision.md)
and [roadmap](ROADMAP.md#proposed-next-milestones) for later milestones
and the deferred discovery and scaling work.

## 19. Current limitations

| Area | Limitation |
| --- | --- |
| Replication | Each puller follows one source. Both nodes must be online for transfer. |
| Discovery | Callers must know peer addresses. |
| Availability | No automatic failover to another node. |
| Recovery | No automatic background repair. |
| Storage | The store keeps whole objects on the local filesystem. |
| Transfers | HTTP uploads and P2P transfers are limited to 64 MiB per object. |
| Distribution | No automatic placement algorithm. |
| Security | No authentication, authorization or TLS. |
| Metadata | No distributed object catalog. |
| Deletion | DELETE removes the selection only. The API retains stored objects. |
| Versioning | No version management by logical name. |
| Consistency | No distributed consensus. |

## 20. References

### User guides

| Document | Contents |
| --- | --- |
| [README.md](../README.md) | Project introduction. |
| [Main documentation](./README.md) | Documentation index. |
| [v0.1 — Local Storage](./v0.1.md) | Storage and integrity. |
| [v0.2 — Storage Nodes](./v0.2.md) | Communication and transfers. |
| [v0.3 — Developer Experience](./v0.3.md) | HTTP API, CLI and configuration. |
| [v0.4 — Observability](./v0.4-observability.md) | Metrics and reconciliation. |
| [v0.5 — Automatic Replication](./v0.5.md) | Catalog selection and recovery. |
| [Commands](./commands.md) | Development commands. |

### Architecture and planning

| Document | Contents |
| --- | --- |
| [Roadmap](./ROADMAP.md) | Project direction and engineering milestones. |
| [RFC 0001](./rfcs/0001-go-interfaces-and-object-transfers.md) | Interfaces and ownership of object transfers. |
| [RFC 0002](./rfcs/0002-peer-messaging.md) | Reusable P2P messaging library. |
| [Tech Spec 0001](./tech-specs/0001-verified-object-transfers.md) | Verified transfers. |
| [Tech Spec 0002](./tech-specs/0002-peer-messaging.md) | Technical proposal for peer messaging. |
| [RFC 0003](rfcs/0003-pull-based-object-replication.md) · [Tech Spec](tech-specs/0003-pull-based-object-replication.md) | Automatic pull and the catalog. |
| [Benchmarks](./benchmarks/0001-verified-object-transfers.md) | Performance measurements and validation results. |

## 21. Conclusion

Storgo's architecture centers on four areas:

```mermaid
flowchart TB
    Storgo[Storgo]
    Storgo --> Storage[Content-Addressable Storage]
    Storgo --> Network[Peer-to-Peer Networking]
    Storgo --> Integrity[Data Integrity]
    Storgo --> Reliability[Reliability and Observability]
    Storage --> Immutable[Immutable Objects]
    Storage --> Dedup[Deduplication]
    Network --> Push[Replication]
    Network --> Pull[Fetch]
    Network --> Auto[Optional catalog pull]
    Integrity --> SHA[SHA-256]
    Integrity --> Verified[Verified Transfers]
    Reliability --> Metrics[Metrics]
    Reliability --> Recovery[Failure Handling]
```

Storgo stores immutable objects. You can request individual transfers
or let B fetch missing selections automatically. The [next proposed
milestone](ROADMAP.md#v06--one-way-folder-sync) adds file paths, revision
tracking and confirmation after a file reaches its destination folder.
