# Implementation Plan 0009 — Secure pairing

| Field | Value |
| --- | --- |
| Status | Accepted in [#179](https://github.com/rafaelmgr12/storgo/pull/179). |
| Decision | [RFC 0009](../rfcs/0009-secure-pairing.md) |
| Contracts | [Tech Spec 0009](../tech-specs/0009-secure-pairing.md) |
| Starting point | [654e7ce](https://github.com/rafaelmgr12/storgo/tree/654e7ce) |
| Exit condition | Two nodes pair without internet access and sync a folder. No other device reads a file, forges a receipt or drives the API, and a paired node never opens a plain port. |

Each step is one PR that builds and passes its own checks. **Users cannot turn
on paired mode before step 11.** Earlier steps add tested code that `storgod`
does not call, or change nothing in open mode. Split a step before it passes 300
changed lines.

## Delivery sequence

```mermaid
flowchart TD
    S1["1. Move identity"] --> S2["2. Key, marker and lock"]
    S2 --> S3["3. TLS in peerconn"]
    S2 --> S4["4. pairing.db and states"]
    S4 --> S5["5. Invites and joining"]
    S6["6. Published objects and receipts"]
    S3 --> S7["7. Peer authorization"]
    S5 --> S7
    S6 --> S7
    S7 --> S8["8. Destination errors"]
    S9["9. HTTP token and loopback"]
    S5 --> S10["10. Offline commands"]
    S8 --> S11["11. Settings, routes and CLI"]
    S9 --> S11
    S10 --> S11
    S11 --> S12["12. End-to-end evidence and guide"]
```

Steps 1, 6 and 9 can start in parallel.

### 1. Move identity

Move `LoadIdentity` from `internal/node` to
[internal/identity](../../internal/identity/identity.go) as `Load`, without
changing behavior.

- [x] The current identity tests pass with no changed assertions.

### 2. Key, marker and lock

Add the files and the startup table of
[section 2](../tech-specs/0009-secure-pairing.md#2-identity-and-files).

- [ ] Cover every row of the table. Stop after each step of entering paired mode,
  reopen in both modes and expect no lost node ID.
- [ ] Reject a truncated key, a readable file and a second process on the lock.
- [ ] The v0.5 and v0.6 binaries refuse the marker with folder sync on and off.

### 3. TLS in peerconn

- [ ] Exchange a frame in both directions with an expired certificate. Refuse a
  wrong key before B sends data, a missing certificate, TLS 1.2 and plain TCP.
- [ ] `CloseKey` interrupts a blocked read and a blocked write of one key and
  leaves other connections open.
- [ ] A handshake that never finishes ends after its limit and frees its slot.
- [ ] Open connections keep their exact bytes.

### 4. pairing.db and states

Add the schema, the queries and the state changes of A and B. Add both new
packages to the table in [AGENTS.md](../../AGENTS.md).

- [ ] Reopen the database. Reject another key in `self`, a newer schema and a
  second active device.
- [ ] Revoke, reopen and expect the key to stay revoked. Repeat the revocation.

### 5. Invites and joining

- [ ] Expire an invite by elapsed time and by wall clock, with an injected clock.
  Replace one, restart with one open and use one twice.
- [ ] Race two devices for one code under the race detector. Exactly one pairs.
- [ ] A wrong secret leaves the invite open.
- [ ] Kill a child process before and after each commit on both nodes. Repeating
  the request completes the pair, or a new code works.
- [ ] Fuzz the code parser. Reject a changed character and an oversized code.

### 6. Published objects and receipts

Add the publication check and the pairing ID to
[internal/folder](../../internal/folder/source.go).

- [x] Accept the current revision. Refuse an old one, a removed file and an
  object outside the folder. Accept bytes shared by a removed and a listed file.
- [x] Refuse a receipt that arrives after the receipts were forgotten, in both
  orders of the two transactions.
- [x] Without a device, `all_saved` is false even for an empty folder.
- [x] Open mode passes the existing tests with no changed assertions.

### 7. Peer authorization

- [ ] Send every request type from an unknown, a paired and a revoked key, and
  with the node ID of another device. Compare the exact answers of the
  [authorization table](../tech-specs/0009-secure-pairing.md#5-messages-and-authorization).
- [ ] Make each check fail and expect a refusal.
- [ ] No error text contains a path or an internal error.

### 8. Destination errors

- [ ] Replace a file after B lists it. B commits nothing, sends no receipt and
  saves the new revision in the next cycle.
- [ ] `not_paired`, `identity` and `network` stay distinct in the status.
- [ ] Change the address and the pairing between two cycles without a restart.

### 9. HTTP token and loopback

Add the middleware, the address check and the client rules of
[section 7](../tech-specs/0009-secure-pairing.md#7-http-and-cli-credentials) as
options that `storgod` does not set yet. The node and the CLI both read the token
file, so [internal/apitoken](../../internal/apitoken/apitoken.go) owns it.

- [x] List the routes from the router and expect 401 from each one except the two
  exemptions, so a new route cannot be forgotten.
- [x] Rotate during requests. The old token fails on the next one.
- [x] Reject `0.0.0.0`, `::` and a LAN address. Accept `127.0.0.1` and `::1`.
- [x] The client refuses a redirect, a plain remote URL, a symlink to a readable
  file and a readable file.

### 10. Offline commands

- [ ] Kill each command after every step. The node never opens a plain port, and
  repeating the command finishes it.
- [ ] After a reset on B, a local edit becomes a conflict and an unchanged file is
  not written again.
- [ ] Both commands refuse to run next to a paired node.

### 11. Settings, routes and CLI

Connect everything in [internal/node](../../internal/node/node.go) and add the
settings and commands. This step makes the feature available.

- [ ] Reject every conflicting setting. In open mode, the new routes return 404
  and no new file or goroutine appears.
- [ ] Release resources after each partial startup failure. No listener opens
  before the receipts match the pairing.
- [ ] In paired mode, `/replicate`, `/fetch` and `/reconcile` return 404.
- [ ] Capture the logs and check that no secret, ID, path or address appears.
- [ ] `pair` reads the code from a pipe and from a terminal.

If this step passes 300 lines, split it into wiring, routes and commands, with
the `security` setting last.

### 12. End-to-end evidence and guide

- [ ] Run each [RFC scenario](../rfcs/0009-secure-pairing.md#acceptance-criteria)
  between real processes and link its test in a verification record.
- [ ] Run paired mode in Docker with an outage, a revocation and a restart.
- [ ] Run the open mode compatibility matrix against v0.5 and v0.6.
- [ ] Measure a cycle at 256 and 4,096 files in both modes.
- [ ] Publish `docs/v0.7.md` with setup, upgrade from v0.6, revocation, backup
  without credentials and recovery. Update the
  [backup guide](../v0.6.md#back-up) and the security notes in the README.
- [ ] Have someone other than the author review the authorization and the
  recovery code. Record the findings.

## Checks for each PR

```sh
gofmt -l .
go test -race ./internal/... ./cmd/storgod
make lint
make check
```

Also run `make sqlc-check` for steps 4 to 6, the
[binary compatibility test](../../.agents/skills/verify-change/SKILL.md) for
steps 1 to 3, 7 and 11, and the three Docker checks for steps 11 and 12. CI must
pass on Linux and macOS. Record any check that did not run.

## Rollback

Before step 11, revert a step and those that depend on it. No user data exists.

After step 11, run `leave-paired-mode` on both nodes before starting an older
binary, then set the `sync_` settings again. Reverting the code without it leaves
nodes that do not start, which is intended. Synced files, `folder.db` and stored
objects stay in place.
