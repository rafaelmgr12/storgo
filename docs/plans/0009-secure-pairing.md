# Implementation Plan 0009 — Secure pairing

| Field | Value |
| --- | --- |
| Status | Accepted in [#179](https://github.com/rafaelmgr12/storgo/pull/179). |
| Decision | [RFC 0009](../rfcs/0009-secure-pairing.md) |
| Contracts | [Tech Spec 0009](../tech-specs/0009-secure-pairing.md) |
| Starting point | [654e7ce](https://github.com/rafaelmgr12/storgo/tree/654e7ce) |
| Exit condition | Two nodes pair without internet access and sync a folder. No other device reads a file, forges a receipt or drives the API, and a paired node never opens a plain port. |

Each step is one PR that builds and passes its own checks. **Users cannot turn
on paired mode before step 15.** Earlier steps add tested code that `storgod`
does not call, or change nothing in open mode. Split a step before it passes 300
changed lines.

## Delivery sequence

```mermaid
flowchart TD
    S1["1. Extract identity"] --> S2["2. Key, marker and lock"]
    S2 --> S3["3. TLS in peerconn"]
    S2 --> S4["4. pairing.db"]
    S4 --> S5["5. Pairing states"]
    S5 --> S6["6. Invites and attempts"]
    S7["7. Published objects and receipts"]
    S3 --> S8["8. Peer authorization"]
    S6 --> S8
    S7 --> S8
    S8 --> S9["9. Destination errors"]
    S5 --> S11["11. Recovery and offline commands"]
    S7 --> S11
    S9 --> S12["12. Integration"]
    S10["10. HTTP token and client"] --> S12
    S11 --> S12
    S12 --> S13["13. HTTP routes"]
    S13 --> S14["14. CLI commands"]
    S14 --> S15["15. Security review and activation"]
    S15 --> S16["16. End-to-end evidence and guide"]
```

Steps 1, 7 and 10 can start in parallel.

### 1. Extract identity

Move `LoadIdentity` from `internal/node` to
[internal/identity](../../internal/identity/identity.go) as `Load`, without
changing behavior.

- [x] The current identity tests pass with no changed assertions.

### 2. Key, marker and lock

Add the files and the startup table of
[section 2](../tech-specs/0009-secure-pairing.md#2-identity-and-files).

- [x] Cover every row of the table. Stop after each step of entering paired mode,
  reopen in both modes and expect no lost node ID.
- [x] Reject a truncated key, a readable file and a second process on the lock.
- [x] The v0.5 and v0.6 binaries refuse the marker with folder sync on and off.

### 3. TLS in peerconn

- [ ] Exchange a frame in both directions with an expired certificate. Refuse a
  wrong key before B sends data, a missing certificate, TLS 1.2 and plain TCP.
- [ ] `CloseKey` interrupts a blocked read and a blocked write of one key and
  leaves other connections open.
- [ ] A handshake that never finishes ends after its limit and frees its slot.
- [ ] Open connections keep their exact bytes.

### 4. pairing.db

Add the schema, migrations and sqlc queries of
[section 4](../tech-specs/0009-secure-pairing.md#4-pairing-state).
Add the new package to the table in [AGENTS.md](../../AGENTS.md).

- [ ] Reopen the database. Reject another key in `self` and a newer schema.
- [ ] Reject a second device while one is `pending` or `paired`.

### 5. Pairing states

Add the state changes of A and B on top of the queries.

- [ ] Try every change from every state. Only those of the RFC diagram work.
- [ ] Revoke, reopen and expect the key to stay revoked. Repeat the revocation.
- [ ] A reply for a replaced, canceled or finished attempt changes nothing, in
  both orders of the two transactions.

### 6. Invites and attempts

- [ ] Expire an invite by elapsed time and by wall clock, with an injected clock.
  Replace one, restart with one open and use one twice.
- [ ] Race two devices for one code under the race detector. Exactly one pairs.
- [ ] Send wrong secrets past the limit. The right one still pairs at once.
- [ ] Fuzz the code parser. Reject a changed character and an oversized code.

### 7. Published objects and receipts

Add the publication check and the pairing ID to
[internal/folder](../../internal/folder/source.go).

- [x] Accept the current revision. Refuse an old one, a removed file, an object
  outside the folder and another folder ID. Accept bytes shared by a removed and
  a listed file.
- [x] Refuse a receipt that arrives after the receipts were forgotten, in both
  orders of the two transactions.
- [x] Without a device, `all_saved` is false even for an empty folder.
- [x] Open mode passes the existing tests with no changed assertions.

### 8. Peer authorization

- [ ] Send every request type from an unknown, a paired and a revoked key, and
  with the node ID of another device. Compare the exact answers of the
  [authorization table](../tech-specs/0009-secure-pairing.md#5-messages-and-authorization).
- [ ] Make each check fail and expect a refusal.
- [ ] No error text contains a path or an internal error.
- [ ] A `pending` or `suspended` device gets the same answers as an unknown one.

### 9. Destination errors

- [ ] Replace a file after B lists it. B commits nothing, sends no receipt and
  saves the new revision in the next cycle.
- [ ] `not_paired`, `identity` and `network` stay distinct in the status.
- [ ] Change the address and the pairing between two cycles without a restart.

### 10. HTTP token and client

Add the middleware, the address check and the client rules of
[section 7](../tech-specs/0009-secure-pairing.md#7-http-and-cli-credentials) as
options that `storgod` does not set yet.

- [x] List the routes from the router and expect 401 from each one except the two
  exemptions, so a new route cannot be forgotten.
- [x] Rotate during requests. The old token fails on the next one.
- [x] Reject `0.0.0.0`, `::` and a LAN address. Accept `127.0.0.1` and `::1`.
- [x] The client refuses a redirect, a plain remote URL, a symlink to a readable
  file and a readable file.

This step needs three PRs to stay within the limit: the token file, the server
and the client.

### 11. Recovery and offline commands

Add the reconciliation of
[section 4](../tech-specs/0009-secure-pairing.md#4-pairing-state)
and the commands of
[section 8](../tech-specs/0009-secure-pairing.md#8-offline-commands).

- [ ] Kill a child process before and after each commit of an acceptance and of a
  revocation. Reconcile once and twice, and expect the same state. No device has
  access before both databases agree.
- [ ] Reconcile with a new, a missing and an older `folder.db`.
- [ ] Kill each command after every step. The node never opens a plain port, and
  repeating the command finishes it.
- [ ] After a reset on B, a local edit becomes a conflict and an unchanged file is
  not written again.
- [ ] Both commands refuse to run next to a paired node.
- [ ] Reset on B with a write interrupted at each point of `dest_pending`. No
  local edit is lost, and no outcome from before the reset is confirmed.
- [ ] Reset on B with an unmounted folder and with an unknown staged file. Nothing
  changes.

### 12. Integration

Connect the components in [internal/node](../../internal/node/node.go) through
its options, with the `Authorizer` that compares both databases. `storgod` does
not set them yet.

- [ ] Change the pairing ID or the folder ID in one database only. The device
  loses access on the next request.
- [ ] Pair two nodes in one process and deliver a file.
- [ ] Release resources after each partial startup failure. No listener opens
  before the reconciliation.
- [ ] In open mode, no new file or goroutine appears.

### 13. HTTP routes

- [ ] Compare each status of the
  [operator contract](../tech-specs/0009-secure-pairing.md#1-operator-contract).
  In open mode, the new routes return 404.
- [ ] In paired mode, `/replicate`, `/fetch` and `/reconcile` return 404.
- [ ] Capture the logs and check that no secret, ID, path or address appears.

### 14. CLI commands

- [ ] `pair` reads the code from a pipe and from a terminal, never an argument.
- [ ] The offline commands ask for confirmation unless `-yes` is given.

### 15. Security review and activation

Someone other than the author reviews identity, TLS, pairing, authorization,
recovery and the HTTP token. **Add the `security` setting only after that review
is recorded and its blocking findings are fixed.**

- [ ] Publish the findings and how each was resolved.
- [ ] Reject every conflicting setting.
- [ ] Every item below that belongs to steps 1 to 14 has a passing test.

### 16. End-to-end evidence and guide

Do not tag v0.7 before this step.

- [ ] Run each [RFC scenario](../rfcs/0009-secure-pairing.md#acceptance-criteria)
  between real processes and link its test in a verification record.
- [ ] Run paired mode in Docker with an outage, a revocation and a restart.
- [ ] Run the open mode compatibility matrix against v0.5 and v0.6.
- [ ] Measure a cycle at 256 and 4,096 files in both modes.
- [ ] Publish `docs/v0.7.md` with setup, upgrade from v0.6, revocation, backup
  without credentials and recovery. Update the
  [backup guide](../v0.6.md#back-up) and the security notes in the README.

## Additional acceptance criteria

The numbers are the steps that prove each item.

- [ ] A pairing grants access only to its approved folder ID. (8, 12)
- [ ] A pending pairing cannot access published objects. (8, 12)
- [ ] A database failure during pairing never grants partial access. (11)
- [ ] A delayed response cannot overwrite a newer join attempt. (5)
- [ ] Revocation prevents late receipts from being committed. (7)
- [ ] Identity reset preserves pending local edits. (11)
- [ ] Recovery after a crash is idempotent. (11)
- [ ] An interrupted recovery never enables open mode. (11)
- [ ] Authorization failures deny access by default. (8)
- [ ] Independent security review is completed before activation. (15)

## Checks for each PR

```sh
gofmt -l .
go test -race ./internal/... ./cmd/storgod
make lint
make check
```

Also run `make sqlc-check` for steps 4, 5, 7 and 11, the
[binary compatibility test](../../.agents/skills/verify-change/SKILL.md) for
steps 1 to 3, 8, 12 and 15, and the three Docker checks for steps 12, 15 and 16.
CI must pass on Linux and macOS. Record any check that did not run.

## Rollback

Before step 15, revert a step and those that depend on it. No user data exists.

After step 15, run `leave-paired-mode` on both nodes before starting an older
binary, then set the `sync_` settings again. Reverting the code without it leaves
nodes that do not start, which is intended. Synced files, `folder.db` and stored
objects stay in place.
