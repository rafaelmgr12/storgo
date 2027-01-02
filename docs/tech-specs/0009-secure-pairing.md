# Tech Spec 0009 — Secure pairing

| Field | Value |
| --- | --- |
| Status | Accepted in [#178](https://github.com/rafaelmgr12/storgo/pull/178). |
| Decision | [RFC 0009](../rfcs/0009-secure-pairing.md) |
| Baseline | [Storgo at 654e7ce](https://github.com/rafaelmgr12/storgo/tree/654e7ce) |
| Target | One source A and one destination B in paired mode, Linux and macOS |

**A decides who may read which folder and what is published. Every check happens
on A, on each request.** If a check cannot run, refuse the request.

## 1. Operator contract

Extend [config](../../internal/config/config.go) with these keys.

| Key | Variable | Default | Meaning |
| --- | --- | --- | --- |
| `security` | `STORGO_SECURITY` | `open` | `open` or `paired` |
| `http_allow_remote` | `STORGO_HTTP_ALLOW_REMOTE` | `false` | Allow HTTP outside loopback in paired mode |
| `api_token_file` | `STORGO_API_TOKEN_FILE` | empty | Token file for the CLI. Empty means the one in the data directory. |

With `paired`, startup fails if `sync_to_id`, `sync_from`, `sync_from_id`,
`pull_from`, `pull_id` or `publish_catalog` is set. `sync_source` or `sync_dest`
selects the role without an ID.

| Command | Route | Result |
| --- | --- | --- |
| `invite [-address HOST:PORT]` | `POST /pairing/invite` | Code and expiry. 409 on B, without a folder or until the current device is revoked. |
| `pair` (code from standard input) | `POST /pairing/join` | Tries once and returns `paired` or `joining`. 409 on A or if already paired. |
| `devices` | `GET /pairing/devices` | Local device ID, peers, state and times |
| `revoke DEVICE` | `DELETE /pairing/devices/{id}` | 200 after access is cut. Repeating it is safe. |
| `address HOST:PORT` | `PUT /pairing/address` | Changes where B looks for A. The key check stays. |
| `token rotate` | None | Replaces the token file |
| `reset-identity`, `leave-paired-mode` | None | Offline. Ask for confirmation unless `-yes` is given. |

All routes return 404 in open mode. A **device ID** is the first 16 hex digits of
the key fingerprint. Both commands that pair print it, so the user can compare.

`address` is needed because laptops change address on most networks and
`sync_from` is not available in paired mode. The default address in a code is
the bound P2P address. `invite` requires `-address` if that one is unspecified,
such as `0.0.0.0`.

## 2. Identity and files

| Path in the data directory | Content |
| --- | --- |
| `node-id` | The node ID in open mode, or the marker `paired` |
| `lock` | Empty. A paired node and the offline commands hold an exclusive `flock` on it. |
| `credentials/identity.json` | Version, node ID and Ed25519 key in PKCS #8 |
| `credentials/pairing.db` | [Pairings](#4-pairing-state) |
| `credentials/api-token` | 32 random bytes in hex |

Write each file to a temporary name, sync it, rename it and sync the directory.
Refuse to start if `credentials` or a file in it is accessible to other users.

**Entering paired mode** follows this order. Listeners start after the last step.

1. Take the lock.
2. Create `identity.json` with the current node ID and a new key. If it exists,
   use it. Fail if its node ID differs from a plain `node-id`.
3. Create `pairing.db` and `api-token` if they are missing.
4. Replace `node-id` with the marker. This commits the mode.

| `node-id` | `identity.json` | `security` | Result |
| --- | --- | --- | --- |
| Plain | Any | `open` | Start in open mode |
| Plain | Missing or same ID | `paired` | Enter or finish entering paired mode |
| Marker | Valid | `paired` | Start in paired mode |
| Marker | Missing or invalid | `paired` | Fail and name `reset-identity` |
| Marker | Any | `open` | Fail and name `leave-paired-mode` |
| Missing | Present | `open` | Fail |
| Missing | Valid | `paired` | Write the marker and start |
| Missing | Missing | Any | New node |

The fingerprint is the SHA-256 of the public key in PKIX form, in lowercase hex.

## 3. TLS

- Use TLS 1.3 only, the ALPN name `storgo/1` and a self-signed certificate made
  at startup from the key. Ignore its names and dates.
- B compares A's fingerprint in `VerifyConnection`, before it sends any
  application data. A mismatch is `ErrIdentity`.
- A requires a client certificate with `RequireAnyClientCert` and passes its
  fingerprint to the handler. It does not refuse unknown keys in the handshake,
  because a new device must be able to pair.
- Disable session tickets, so each connection proves the key again.
- Apply the [limits](#9-limits) of the handshake, the connection and the slots.

[peerconn](../../internal/peerconn/listener.go) registers the fingerprint of a
connection before it calls the handler. `CloseKey` closes every registered
connection of one key. `peer` uses the same dialer for all its requests instead
of `p2p.Call`.

A prototype with Go 1.27.5 confirmed that pinning accepts an expired
certificate, a wrong key ends the handshake before B sends data, and a plain
request gets no answer from a TLS node. A v0.6 node closes a TLS connection.

## 4. Pairing state

`pairing.db` uses [sqlitedb](../../internal/sqlitedb/migrate.go) with its own
migrations and a third entry in [sqlc.yaml](../../sqlc.yaml).

| Table | Columns |
| --- | --- |
| `self` | One row: `fingerprint` of the local key |
| `devices` (A) | `pairing_id` key, `fingerprint`, `node_id`, `folder_id`, `created_at`, `paired_at`, `revoked_at` |
| `remote` (B) | One row: `attempt_id`, `state`, `address`, `fingerprint`, `node_id`, `secret`, `created_at` |

`devices` records who was approved, with which key, for which folder and by which
pairing. The times give its state, so the two cannot disagree.

| State on A | Condition | Access |
| --- | --- | --- |
| `pending` | `paired_at = 0` and `revoked_at = 0` | None |
| `paired` | `paired_at > 0` and `revoked_at = 0` | The folder in `folder_id` |
| `suspended` | `pending` or `paired`, but `folder.db` has another folder ID | None |
| `revoked` | `revoked_at > 0` | None |

A unique partial index on `devices(revoked_at) WHERE revoked_at = 0` allows one
device in `pending` or `paired`. Startup fails if `self` names another key. An
empty `self` adopts the current one. Keep revoked rows for `devices`.

`suspended` is computed, not stored. It happens when `folder.db` was deleted to
start over. The user revokes the device and invites it again to approve the new
folder. Nothing approves it automatically.

`catalog.db`, `folder.db` and `pairing.db` stay independent. They cannot commit
together, so **access needs both sides to agree**: a `paired` row whose
`pairing_id` equals `receipts_from` and whose `folder_id` equals the one in
`folder.db`.

One mutex in `internal/pairing` serializes invites, acceptance and revocation.
An open invite is only in memory: the SHA-256 of its secret and its start time.
It expires when `time.Since` or the wall clock difference reaches 10 minutes.

**The code** is `storgo1-` and lowercase base32 without padding of a version
byte, the 16-byte secret, the 32-byte fingerprint, the address and the first
four bytes of a SHA-256 checksum. The checksum catches copying mistakes. It
proves nothing.

**A accepts a code** in this order, holding the mutex.

1. If the key is the current device, answer `pair_ok` if it is `paired`, continue
   at step 4 if it is `pending` and refuse it if it is `suspended`.
2. Refuse without an open invite, with a wrong secret (constant-time comparison),
   or if the node ID is malformed or A's own.
3. Insert the device as `pending` with a new 32-byte pairing ID and the current
   folder ID, and commit. Clear the invite.
4. Set `receipts_from` to the pairing ID. This forgets all earlier receipts.
5. Set `paired_at` if the row is still not revoked. Access starts here.
6. Answer `pair_ok`.

If step 4 or 5 fails, the device stays `pending` without access and A answers
`pairing unavailable`. B repeats the request, which resumes at step 4.

**B joins** by committing `remote` as `joining`, with a new random `attempt_id`,
before it connects. It repeats the request at every retry interval and at
startup. A new code replaces a `joining` row and its attempt.

- `pair_ok` stores A's node ID, sets `paired` and clears the secret.
- `pairing refused` deletes the row. Any other failure keeps it.

Both changes run in one transaction **only if the row still has the `attempt_id`
of the request**. A late reply to a replaced or canceled attempt changes nothing.
The `attempt_id` never leaves B.

**Wrong secrets** never close, shorten or count against an invite, so a stranger
cannot cancel it. A connection carries one attempt. A checks the secret first, so
the right one always works. After 10 wrong ones in a minute, close the connection
of the next wrong ones without an answer and log only their count. B treats that
as any other failure and keeps trying.

**Revocation on A** runs in this order.

1. Commit `revoked_at`. New requests now fail.
2. Call `CloseKey`.
3. Forget receipts and clear `receipts_from`.

Revoking on B deletes the `remote` row and sends nothing to A.

**Reconciliation** runs on A at startup, before the listener opens. A failure
stops the startup. It can be interrupted and repeated.

- With a `pending` or `paired` device for the current folder ID, set
  `receipts_from` to its pairing ID. Then set `paired_at` if it is missing.
- Otherwise clear `receipts_from`. This covers a `suspended` device and finishes
  step 3 of a revocation.

## 5. Messages and authorization

The [current framing](../../pkg/p2p/frame.go) and messages stay the same inside
TLS. IDs are shortened here.

```jsonl
{"type":"pair","node_id":"bbbb","secret":"5555"}
{"type":"pair_ok","node_id":"aaaa"}
{"type":"error","error":"pairing refused"}
{"type":"error","error":"pairing unavailable"}
{"type":"error","error":"not paired"}
{"type":"error","error":"not published"}
```

| Request in paired mode | Any other key | `paired` device |
| --- | --- | --- |
| `pair` | Run the steps of section 4 | `pair_ok` |
| `folder`, `folder_unconfirmed`, `folder_receipt` | `not paired` | Allowed if `node_id` matches the pairing |
| `get` | `not paired` | Allowed if the object is published |
| `put`, `catalog`, `hello` and others | `not paired` | `unknown request` |

Each consumer defines the small interface that it needs, so its tests use no
SQLite or TLS.

```go
// In internal/node/peer.
type Authorizer interface {
	Authorize(ctx context.Context, fingerprint string) (Authorization, error)
}
type Authorization struct{ PairingID, NodeID, FolderID string }

type Publisher interface {
	IsPublished(ctx context.Context, folderID, objectID string) (bool, error)
}

// In internal/node.
type ConnectionCloser interface{ CloseKey(fingerprint string) }
```

`internal/node` implements `Authorizer`, because only it sees both databases. It
returns an `Authorization` only if they agree as [section 4](#4-pairing-state)
requires. Any error denies access with the same answer as a refusal. Send fixed
error texts only. A stored object that is
published but damaged answers `object unavailable`.

An object is published if `binding` has the authorized folder ID and one row of
`source_files` has the object ID, `listed = 1` and a positive revision, as in
`ListEntries`. In the prototype this query took 0.3 ms
with 4,096 files, so it needs no index and `folder.db` keeps its schema.

`Confirm` also takes the pairing ID and compares it with `receipts_from` in its
transaction. In open mode the caller passes `sync_to_id`.

## 6. Folder sync on both nodes

| B receives | Error class | Effect |
| --- | --- | --- |
| `not published` | `changed` | Commit nothing and send no receipt. Continue with the next file. |
| `not paired`, or no pairing yet | `not_paired` | End the cycle. Try again at the normal interval. |
| Another key at A's address | `identity` | End the cycle |
| `object unavailable` | `object` | `blocked`, as today |

B reads the address and the key from `pairing` for each request, so `pair`,
`address` and `revoke` need no restart.

`all_saved` on A also requires a `paired` device. Otherwise an empty folder would
look saved after a revocation. The status gains `device`, the ID of the paired
device, or an empty string. Omit the field in open mode.

## 7. HTTP and CLI credentials

- Check the address returned by the listener with `IsLoopback`, and fail before
  serving. Set `STORGO_HTTP_ALLOW_REMOTE` in the Dockerfile.
- Run the token check as middleware for every route, including unknown ones and
  `/metrics`. Exempt `/health` and `/ready`. Use `Authorization: Bearer`, compare
  hashes in constant time and answer 401 with `WWW-Authenticate: Bearer`.
- Read the token file on each request, so a rotation applies at once. Answer 503
  if it cannot be read.
- `/health` includes `node_id` only with a valid token.
- Answer 404 to `/replicate`, `/fetch` and `/reconcile`.
- Set `Cache-Control: no-store` on the reply that carries a code.

The CLI sends a token if `api_token_file` is set or `security` is `paired`. It
opens the file and requires a regular file, owned by the current user or root,
with no permission for others. It refuses an `http` URL unless the host is
`localhost` or a loopback IP. An authenticated client follows no redirects.

## 8. Offline commands

Each command takes the lock and fails if a paired node holds it. Every step can
be repeated. Stopping between steps leaves the old pairing, no pairing or a node
that does not start, and never an open one.

`reset-identity`:

1. On B, run the existing [recovery](../../internal/folder/recover.go), which
   finishes the write in `dest_pending` and cleans the staging directory. **Stop
   without changing anything else** if the folder is not mounted or staging may
   hold the only copy of a local edit.
2. In `pairing.db`, revoke the current device, delete `remote` and clear `self`
   in one transaction. Create the file if it is missing.
3. In `folder.db`, forget receipts and clear `receipts_from` on A. On B, reset
   `dest_files` as
   [`sync-accept`](0006-one-way-folder-sync.md#3-folder-binding-and-stored-state)
   does. No outcome of the old identity can then be confirmed under the new one.
4. Replace the token.
5. Replace `identity.json` with a new key and node ID. It comes last, so a new
   identity proves that every other step finished.

The node then needs a new pairing. Skip steps 1 and 3 if `folder.db` does not
exist. Recovery must come before step 3, because it records an outcome.

`leave-paired-mode` runs steps 1 to 3, deletes `credentials/` and then writes a
new node ID to `node-id`. The plain ID comes last, so an interrupted command
cannot open a plain port.

## 9. Limits

These are initial values. The tests of the plan confirm or change them. They are
constants, not settings.

| Limit | Value |
| --- | --- |
| Life of an invite | 10 minutes |
| Open invites | 1 |
| Devices in `pending` or `paired` | 1 |
| Length of a code | 1 KiB |
| TLS handshake | 10 seconds |
| Whole connection, handshake included | 30 seconds, as today |
| Simultaneous connections | 32, as today |
| Retry interval of B | 30 seconds |
| Wrong secrets answered | 10 per minute |

## 10. Packages

| Package | Files |
| --- | --- |
| `internal/identity` | `identity.go`, `key.go`, `marker.go`, `lock.go`, `reset.go` |
| `internal/pairing` | `pairing.go`, `code.go`, `invite.go`, `join.go`, `revoke.go`, `state.go`, `queries.sql`, `migrations/`, `pairingdb/` |
| `internal/peerconn` | `listener.go`, `dialer.go`, `tls.go` |
| `internal/node` | `pairing.go` authorizes and orders each change across databases. `recovery.go` reconciles at startup and runs the offline commands. |
| `internal/privatefile` | Checks, reads and replaces the private files of `identity` and `apitoken` |
| `internal/apitoken` | Reads and replaces the token file for the node and the CLI |
| `internal/httpapi`, `internal/httpclient` | `auth.go` in each |

Add no framework or library.

## 11. Logs and compatibility

Log `pairing_invited`, `pairing_accepted`, `pairing_refused` and
`pairing_revoked` without any ID, address or code. Request logs keep their
bounded route names.

| A | B | Result |
| --- | --- | --- |
| Open | Open or older | As today |
| Paired | Open or older | No data. The old node reports a network error. |
| Open or older | Paired | No data. B reports `network`. |

- `folder.db` and `catalog.db` keep their schemas. Older binaries refuse to start
  on a paired data directory because of the marker.
- An open node takes no lock. Stop it before starting the same directory in
  paired mode.
- Unknown devices can still occupy connections, for up to 30 seconds each.
- Paired mode is not available on Windows.

The [RFC scenarios](../rfcs/0009-secure-pairing.md#acceptance-criteria) define
acceptance.
