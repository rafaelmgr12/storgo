# Implementation Plan 0006 — One-way folder sync

| Field | Value |
| --- | --- |
| Status | Accepted in [#122](https://github.com/rafaelmgr12/storgo/pull/122). Steps 1 to 11 are complete. Step 12 needs participants. |
| Decision | [RFC 0006](../rfcs/0006-one-way-folder-sync.md) |
| Contracts | [Tech Spec 0006](../tech-specs/0006-one-way-folder-sync.md) |
| Starting point | [2617419](https://github.com/rafaelmgr12/storgo/tree/2617419) |
| Exit condition | A file saved on A while B is off reaches B's folder after B returns. A shows "Saved" only after the receipt, and no local edit on B is lost. |

Each step is one PR that builds and passes its own checks. **Users cannot turn
on folder sync before step 9.** Steps 1 to 8 add tested code that `storgod`
does not call. Split a step before it passes 300 changed lines. Use disposable
data throughout.

## Delivery sequence

```mermaid
flowchart TD
    S1["1. Prove the swap on macOS"] --> G{"Specification accepted?"}
    G -->|No| R["Revise the RFC and specification"]
    G -->|Yes| S2["2. Share the migration runner"]
    S2 --> S3["3. Folder state and binding"]
    S3 --> S4["4. Scan on A"]
    S3 --> S6["6. Save on B"]
    S4 --> S5["5. Peer messages"]
    S6 --> S7["7. Crash recovery"]
    S5 --> S8["8. Cycle on B"]
    S7 --> S8
    S8 --> S9["9. Settings and node wiring"]
    S9 --> S10["10. Status and folder ID confirmation"]
    S10 --> S11["11. End-to-end evidence and guide"]
    S11 --> S12["12. Five-person trial"]
```

### 1. Prove the swap on macOS

Add the swap for Linux and macOS in `internal/folder`, with
`golang.org/x/sys` as a direct dependency. This is the only code to merge
before the specification is accepted.

- [x] Swap two files in different directories opened through `os.Root`. Check
  both contents, a missing destination and a destination that is a directory.
- [x] Keep the old file open, swap it, link it under a second name and write
  through the open handle. The late write must appear under the second name.
- [x] Return a distinct error when the filesystem does not support the swap.

**Gate.** Both CI systems pass without skips. Record the macOS run in the
specification. If macOS fails, return to the RFC alternative that sets the old
file aside, and stop here.

### 2. Share the migration runner

Move the runner and connection settings out of
[internal/catalog](../../internal/catalog/catalog.go) into
[internal/sqlitedb](../../internal/sqlitedb/migrate.go). Behavior and existing
migrations stay the same.

- [x] The current catalog and migration tests pass with no changed assertions.
- [x] `make sqlc-check` reports no difference in generated code.

### 3. Folder state and binding

Add `folder.db`, its migrations and queries, the folder binding and the path
check from [section 3](../tech-specs/0006-one-way-folder-sync.md#3-folder-binding-and-stored-state)
and [section 4](../tech-specs/0006-one-way-folder-sync.md#4-scanning-on-a).
Add `internal/folder` to the package table in [AGENTS.md](../../AGENTS.md).

- [x] Reopen the database, reject the other role, a newer schema and an
  unreadable file. Never replace an existing database.
- [x] Remove or change `.storgo/id` and expect an error. Move the folder and
  expect success. Delete `folder.db` and expect the same root ID with a new
  folder ID.
- [x] Fuzz the path check. An accepted path must stay local according to
  `filepath.IsLocal`.

### 4. Scan on A

- [x] Record X, Y and X again as revisions 1, 2 and 3. Touching a file adds no
  revision. A startup scan finds an edit that kept the size and time.
- [x] Change a file between observations and during the copy. Test 64 MiB, one
  byte more, an unreadable file, symlinks, special files and ignored names.
- [x] Delete and restore a file. Make one directory unreadable and check that
  its files stay listed.
- [x] Inject the clock and the wait. Do not sleep in tests.

### 5. Peer messages

Add both requests to the [dispatcher](../../internal/node/peer/transfer.go) and
connect them to the state from steps 3 and 4.

- [x] Run 0, 1, 255, 256, 257 and 513 entries. Encode a full page of
  1,024-byte paths made of `<`, quotes and U+2028 below 1 MiB.
- [x] Reject duplicate keys at both levels, missing or unknown fields,
  unordered paths, invalid cursors and hostile paths.
- [x] Reject a receipt with a wrong node, folder, revision or object. Repeat a
  valid one. `blocked` must not replace `saved`.
- [x] Old messages keep their exact bytes.

### 6. Save on B

- [x] Cover every row of the
  [destination table](../tech-specs/0006-one-way-folder-sync.md#5-saving-on-b),
  including a file that appears before the link.
- [x] Edit the destination between the comparison and the swap through a test
  hook. Both versions remain and the outcome is `conflict`.
- [x] Replay a conflict and count the copies. Occupy the conflict name with
  other bytes and expect `name_taken`.
- [x] Replace a parent directory with a symlink to an outside folder. Nothing
  is written there.
- [x] Map a full disk, missing permission and unsupported swap to their
  reasons. Stored objects do not change when the user edits a delivered file.

### 7. Crash recovery

- [x] Kill a child process after each of these points: staging, the
  `dest_pending` commit, the link or swap, the outcome commit and the removal
  of the staged file. Reopen and expect one correct file and no lost edit.
- [x] Repeat the kill after a swap that removed a local edit. The edit is saved
  under the local name before its staged name disappears.
- [x] Repeat the kill after a link, then edit the destination. Recovery makes no
  extra copy.
- [x] Block the local name and expect the role to stop with the edit in staging.

### 8. Cycle on B

Connect paging, download, saving and receipts through an adapter in
[pull](../../internal/node/pull/adapter.go). Use fake sources and waits.

- [x] Fail one file and check that later files arrive. Fail page two and check
  that the next cycle starts at page one.
- [x] Lose a receipt or its answer. B resends after a restart and the outcome
  does not change.
- [x] Offer an older revision, the same revision with another object, a changed
  node ID and a changed folder ID. No file changes.
- [x] Cancel during a page, a download, a save and the wait. Nothing keeps
  running under the race detector.

### 9. Settings and node wiring

Add the five settings and start the configured role from the
[node](../../internal/node/node.go). Update `config.yaml.example` and the
[configuration guide](../v0.3.md#configuration).

- [x] Reject every invalid combination from the
  [operator contract](../tech-specs/0006-one-way-folder-sync.md#1-operator-contract).
- [x] Release resources after each partial startup failure. Close during a scan
  and a transfer before closing the database.
- [x] With both roles off, create no `folder.db`, `.storgo` or new goroutine.
- [x] Capture the logs and check that no path, ID or address appears.

### 10. Status and folder ID confirmation

- [x] Cover each state, paging, both roles and 404 without a role.
- [x] `all_saved` stays false before the first scan, after a failed scan and
  with a file that is `waiting`, `blocked` or `not_synced`.
- [x] `sync-accept` rejects an ID that B has not seen. After it succeeds,
  local edits still become conflicts.
- [x] Route labels and request logs contain no ID or path.

### 11. End-to-end evidence and guide

- [x] Add a binary test and `make docker-e2e-folder` for the outage with a real
  PDF, a conflict and a failed folder write.
- [x] Link a passing test to each
  [RFC scenario](../rfcs/0006-one-way-folder-sync.md#acceptance-criteria) in a
  verification record.
- [x] Run old and new binaries against each other in both roles. Extend the
  existing [compatibility tests](../../cmd/storgod/compatibility_test.go).
- [x] Measure an unchanged scan and cycle at 256 and 4,096 files, and the disk
  used after 50 edits of a 10 MB file.
- [x] Publish a two-terminal guide with setup, status, conflicts, backup,
  recovery and removal.

### 12. Five-person trial

**On hold.** The trial moved to the [desktop pilot](../ROADMAP.md#v09--desktop-pilot),
so that participants do not need a terminal. It no longer blocks v0.6. A false
"Saved" or a lost edit still stops it.

## Checks for each PR

```sh
gofmt -l .
go test -race ./internal/folder/... ./internal/node/...
make lint
make check
```

Also run `make vuln` for step 1, `make sqlc-check` for steps 2 and 3, and the
[binary compatibility test](../../.agents/skills/verify-change/SKILL.md) for
steps 5 and 8. Run both existing Docker checks for steps 8, 9 and 11. CI must
pass on Linux and macOS. Record any check that did not run.

## Rollback

Before step 9, revert a step and those that depend on it. No user data exists.

After step 9, stop the node and remove the `sync_` settings before starting an
older binary. Keep `folder.db` and `.storgo` in case folder sync is turned on
again. Before deleting `.storgo`, check that `.storgo/staging` holds no local
edit. Delivered files, conflict copies, `catalog.db` and stored objects stay
in place.
