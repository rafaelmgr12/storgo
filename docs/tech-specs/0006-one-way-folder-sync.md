# Tech Spec 0006 — One-way folder sync

| Field | Value |
| --- | --- |
| Status | Accepted in [#121](https://github.com/rafaelmgr12/storgo/pull/121), after the [macOS check](#5-saving-on-b) passed. Status fields, recovery and diagnostics were clarified during implementation. |
| Decision | [RFC 0006](../rfcs/0006-one-way-folder-sync.md) |
| Baseline | [Storgo at 77c9419](https://github.com/rafaelmgr12/storgo/tree/77c94192a9a8c800dec034814f9dadf3b6d9ee6e) |
| Target | One source folder on A, one destination folder on B, trusted network, Linux and macOS |

**A decides what is current. B decides how to save it.** A shows a revision as
saved only after B's receipt.

## 1. Operator contract

Both roles are off by default. Extend [config](../../internal/config/config.go)
with these keys.

| Key | Variable | Node | Meaning |
| --- | --- | --- | --- |
| `sync_source` | `STORGO_SYNC_SOURCE` | A | Existing folder to publish |
| `sync_to_id` | `STORGO_SYNC_TO_ID` | A | Node ID of B |
| `sync_dest` | `STORGO_SYNC_DEST` | B | Existing folder to write |
| `sync_from` | `STORGO_SYNC_FROM` | B | Host and P2P port of A |
| `sync_from_id` | `STORGO_SYNC_FROM_ID` | B | Node ID of A |

Startup fails if a role is incomplete, both roles are set, an ID is malformed
or local, the folder is missing, or the folder and data directory contain one
another. Resolve symlinks in both paths before comparing them. The pull
settings of v0.5 are independent and can be used on the same node.

| Command | Route | Result |
| --- | --- | --- |
| `storgod sync-status` | `GET /sync/status` | 200 with a summary and one page of files |
| `storgod sync-accept FOLDER_ID` | `PUT /sync/source/{id}` | 200 after B binds to A's new folder ID |

Both routes return 404 without a role. `sync-accept` also returns 404 on A,
400 for a malformed ID and 409 unless the ID is the one B last saw. It takes no
request body. Neither route appears in logs with an ID or a path.

The status has `role`, `scanned_at`, `all_saved`, `counts` and up to 256
`files` in path order. Pass `next_cursor` as the `after` query parameter. Each
file has `path`, `revision`, `state`, `reason`, `saved_revision` and `saved_at`.

| State on A | Condition for the current revision |
| --- | --- |
| `waiting` | No receipt |
| `blocked` | B reported a failure |
| `saved` | Receipt with outcome `saved` |
| `conflict` | Receipt with outcome `conflict` |
| `not_synced` | The last scan could not record the file |

`all_saved` is true only if a scan finished since startup and every listed
file is `saved` or `conflict`. It is false if any file is `not_synced`, any
name is unsupported, any directory is unreadable or the last scan failed.
Ignored files, symlinks and special files appear in `counts` and do not affect
it. On B, the status shows local outcomes, pending receipts and the last error
class. A pending receipt also makes `all_saved` false there.

`scanned_at` is the time when the last finished scan or cycle **started**, so an
edit made while it ran is not claimed as covered. The status also has
`folder_id`, `last_error` and, on B, `seen_folder_id` and a `receipt_pending`
flag for each file. Accepting the ID that B already uses returns 200 and changes
nothing.

## 2. Ownership and lifecycle

| Package | Owns |
| --- | --- |
| `internal/folder` | `folder.db`, scanning, saving, crash recovery and schedules |
| `internal/node/peer` | The two new messages and their validation |
| `internal/node/pull` | Adapter from the peer protocol to `internal/folder` |
| `internal/node` | Role validation, startup and shutdown |

`internal/folder` does not import `node` or `peer`. It uses the
[object store](../../internal/store/object_store.go) through narrow interfaces.
Keep the v0.5 [manager](../../internal/replication/manager.go) unchanged. It
handles bare IDs, and a shared abstraction would have one real user per side.

Start one goroutine for the configured role after the peer listener. A remote
failure does not affect `/ready`. On close, cancel the goroutine, close the
peer listener, wait for both and then close `folder.db`. Hold no database
transaction or lock during file or network I/O.

## 3. Folder binding and stored state

On first use, create `.storgo/id` in the folder with a random 32-byte hex root
ID and save the same ID in `folder.db`. If they differ later, or the file is
missing, fail the scan or cycle. This detects an unmounted disk, whose mount
point looks like an empty folder. Moving the folder keeps the binding. A new
`folder.db` adopts an existing `.storgo/id`.

Keep `<data>/folder.db` private to the OS user. Use the connection settings
and migration rules of the [catalog](0003-pull-based-object-replication.md#3-sqlite-catalog),
with separate migrations and sqlc output.

| Table | Columns |
| --- | --- |
| `binding` | One row: `role`, `root_id`, `folder_id`, `seen_folder_id`, `receipts_from` |
| `source_files` | `path` key, `revision`, `object_id`, `size`, `mtime_ns`, `listed`, `problem` |
| `source_revisions` | `path` and `revision` key, `object_id`, `outcome`, `reason`, `confirmed_at` |
| `dest_files` | `path` key, `revision`, `object_id`, `delivered_id`, `outcome`, `reason`, `receipt_pending` |
| `dest_pending` | One row: `path`, `revision`, `object_id`, `previous_id`, `staged_name` |

Compare paths as bytes. Refuse to open a database created for the other role.
A creates `folder_id` with its index. B sets it from the first valid page.
`sync-accept` replaces it and resets every `revision` and `outcome`
in `dest_files`.
It keeps `delivered_id`, so local edits are still detected.

A saves `sync_to_id` in `receipts_from`. If the setting names another node at
startup, A clears every outcome in the same transaction. A receipt from one node
says nothing about another. The folder ID and revisions stay, so a node that
already has the files only [sends its receipts again](#7-bs-cycle-and-diagnostics).
An upgrade from the first schema also clears them, because it did not record the
sender.

## 4. Scanning on A

Run a scan at startup and 30 seconds after each scan ends.

1. Check the binding. Walk the folder through `os.Root` without following
   symlinks. Skip `.storgo` and the
   [ignored names](../rfcs/0006-one-way-folder-sync.md#2-keep-folder-state-apart-from-the-shared-catalog).
2. Select new files and files whose size or modification time changed. On the
   startup scan, also hash unchanged files, select those with a new digest and
   store again any object that no longer opens.
3. Wait two seconds once, then read the metadata of the selected files again.
   Mark files that changed as `unstable`.
4. Copy each remaining file with `ObjectStore.Put`. Return a read error past
   64 MiB, so that nothing larger is stored. Compare size, modification time and
   file identity after the copy.
   A failed check can leave an unused object, which stays private.
5. If the object ID is new, insert the next revision and update the file in one
   transaction. Otherwise update only the metadata.
6. After a complete walk, set `listed` to 0 for paths that were not found. Do
   not do this below a directory that could not be read.

Use the problems `too_large`, `unreadable`, `unstable` and `object`. The last
one means that the stored object is corrupt, which Storgo never replaces, or
that A could not store it, for example because its disk is full. Files below a
directory that could not be read become `unreadable`. Keep listing the last
recorded revision while a file has a problem. Unsupported names are only
counted, because they may not be valid text.

A valid path is slash-separated UTF-8 of at most 1,024 bytes, with components
of at most 255 bytes. It has no empty, `.` or `..` component, control character
or backslash. `.storgo` and names containing `.storgo-conflict-` or
`.storgo-local-` are reserved. Compare them without case or invisible
characters, which some macOS filesystems ignore. A and B apply the same check.

## 5. Saving on B

Process entries in order. Skip a revision that already ended as `saved` or
`conflict`. Retry a `blocked` one on each cycle. Apply the
[revision rules](../rfcs/0006-one-way-folder-sync.md#3-b-pulls-entries-and-applies-newer-revisions)
before any download.

1. Fetch the object if it is absent. Copy it to `.storgo/staging`, verify its
   digest during the copy and sync the file. New files get mode 0600. A
   replacement keeps the permission bits of the old file.
2. Create missing parent directories with mode 0700. Refuse a symlink in any
   component. Commit `dest_pending` before touching the destination.
3. Compare the destination with the new object and `delivered_id`, following
   the table below.
4. Sync the changed directories. In one transaction, update `dest_files`, set
   `receipt_pending` and remove `dest_pending`. Then delete the staged file.

| Destination | Action | Outcome |
| --- | --- | --- |
| Missing | Hard link the staged file to the name. If the name now exists, compare again. | `saved` |
| New object | Nothing | `saved` |
| `delivered_id` | Swap the staged file and the destination | `saved`, or `conflict` after a race |
| Other regular file | Hard link the staged file to the conflict name | `conflict` |
| Directory or special file | Nothing | `blocked` |

Set `delivered_id` to the new object for both final outcomes. Compare again at
most three times per cycle, then report `blocked` with the reason `busy`.

**Swap.** Use `Renameat2` with `RENAME_EXCHANGE` on Linux and `RenameatxNp`
with `RENAME_SWAP` on macOS, relative to directories opened through `os.Root`.
This needs `golang.org/x/sys` v0.24.0 or later as a direct dependency. Hash the
file that came out. If it is neither `delivered_id` nor the new object, a user
edited it during the comparison. Hard link that file beside the destination
under the local name and record `conflict`. The link keeps later writes from a
program that still has the file open. A swap also succeeds if the destination
has just become a directory. In that case swap back and report `path`. If the
local name would be too long, report `path` before the swap.

The [swap tests](../../internal/folder/swap_test.go) passed in CI on
[macOS arm64](https://github.com/rafaelmgr12/storgo/actions/runs/51868596551/job/160360050356)
with Go 1.26.12, and on Linux.

**Names.** `report.pdf` at revision 3 becomes `report.storgo-conflict-r3.pdf`.
An edit caught by the swap becomes `report.storgo-local-r3-1a2b3c4d.pdf`, with
the first eight digits of its digest. An existing conflict copy with the same
bytes counts as done. Never replace different bytes.

Use the reasons `disk_full`, `permission`, `path`, `name_taken`, `no_swap`,
`object`, `busy` and `io`. A name that becomes too long is `path`.

### Recovery

At the start of every cycle, inspect the staging directory. An error can
interrupt a change as well as a crash can.

- A copy has the suffix `.part` until it is complete and synced. Delete any
  leftover `.part` file.
- Without a `dest_pending` row for it, delete a staged file only if it has
  another hard link or its bytes are in the object store. Otherwise it may be a
  local edit from before `folder.db` was lost or restored. Keep it and stop.
- With a row, the change already happened if the staged file is the same file as
  the destination or conflict copy through a hard link, if it matches
  `previous_id`, or if the destination matches the new object. Record that
  outcome and delete the staged name. Processing the entry again could report a
  false conflict if A has moved to a later revision.
- If the staged file matches the new object and the destination does not, nothing
  changed. Delete the staged name and process the entry again.
- Any other staged file is a local edit that the swap removed. Save it under
  the local name, record `conflict` and only then delete the staged name.

If the edit cannot be saved, keep it in staging and stop the role with an error.

## 6. TCP v1 extension

Use one request and one response per connection, with the
[current framing](../../pkg/p2p/frame.go). Existing messages do not change.
IDs are shortened here.

```jsonl
{"type":"folder","node_id":"bbbb","after":"docs/a.pdf"}
{"type":"folder_page","node_id":"aaaa","folder_id":"ffff","entries":[{"path":"docs/b.pdf","revision":3,"object_id":"cccc","size":120}],"next_cursor":null}
{"type":"folder_unconfirmed","node_id":"bbbb","after":"docs/a.pdf"}
{"type":"folder_receipt","node_id":"bbbb","folder_id":"ffff","path":"docs/b.pdf","revision":3,"object_id":"cccc","outcome":"saved","reason":""}
{"type":"folder_receipt_ok","node_id":"aaaa"}
{"type":"error","error":"folder unavailable"}
```

- Omit `after` on the first page. List at most 256 entries with `listed` 1, in
  increasing byte order. The cursor is the last path of a full page if more
  entries exist, otherwise null.
- `folder_unconfirmed` takes the same fields and gets the same reply. It lists
  only entries whose current revision has no outcome or is `blocked`. An older A
  answers `unknown request`, and B then skips this step.
- Encode pages without HTML escaping. A path then grows at most twofold, so a
  full page stays below the 1 MiB frame limit.
- A answers `folder unavailable` if the role is off or `node_id` is not
  `sync_to_id`. It answers `invalid cursor` or `unknown revision` when they
  apply. No path or database error crosses the wire in an error.
- B requires every field, the expected node ID, valid and ordered paths, a
  positive revision, a canonical object ID and a size of 0 to 64 MiB. Reject
  duplicate keys at both levels, unknown fields and trailing data. Validate the
  whole page before using it.
- Download objects through the existing `get` with the source check of v0.5.
  Reject an object whose size differs from the entry.

A accepts a receipt if its node ID, folder ID, path, revision and object ID
match `source_revisions`. `saved` and `conflict` are final and replace
`blocked`. `blocked` never replaces a final outcome. If B handles a revision
again after losing its database, its new final outcome replaces the old one.
Set `confirmed_at` from A's clock when the outcome changes. Commit before
answering.

## 7. B's cycle and diagnostics

Run a cycle at startup and 30 seconds after each cycle ends. Send pending
receipts first, then read the pages and send each new receipt after its commit.
Clear `receipt_pending` only after A's answer. A failed receipt does not stop
later files. If A cannot be reached while B resends, leave the rest for the next
cycle and go on to the pages. Handling a file again makes a new `blocked`
receipt only if the reason changed.

After the last page, ask A for its unconfirmed entries. If B already handled the
same revision and object, send its receipt again, even if A acknowledged it
before. A loses receipts when its data is restored from an older backup. This
also repeats matching `blocked` receipts on each cycle, which change nothing.

Stop the cycle on a node ID or folder ID mismatch. For a changed folder ID,
save it in `seen_folder_id` and wait for `sync-accept`. For a revision that
went backwards, count it and continue with other files.

Emit one `folder_scan` log per scan and one `folder_cycle` log per cycle, with
the outcome, duration, counts and first error class. Omit paths, IDs, raw
errors and addresses. Outcomes are `complete`, `partial`, `failed` and
`interrupted`. A cycle can also be `unavailable`, when no page arrived, or
`stopped`, when a local edit stays in staging. Error classes are the problems
and reasons above and `folder`, `database`, `canceled`, `staged_edit`,
`folder_id`, `identity`, `protocol`, `unavailable`, `network`, `transfer`,
`receipt`, `revision` and `unsupported`.

## 8. Compatibility and limits

- An older A answers `unknown request`. B reports the source as unavailable and
  changes no file. An older B never sends the new messages.
- Folder objects never enter `shared_objects`. A peer that knows an ID can
  still read the object, as in v0.5.
- For a rollback, stop the node and remove the `sync_` settings before starting
  the older binary, which rejects unknown keys. Keep `folder.db` and `.storgo`.
- A binary without `receipts_from` refuses to open a migrated `folder.db` for
  either role. To keep folder sync on such a binary, restore a backup of the data
  directory from before the upgrade.
- Memory holds one page and one transfer, plus the paths selected in a scan.
  Each cycle makes at least `ceil(N / 256)` page requests for N files, and one
  more for the unconfirmed entries.
- The [trust boundary](../rfcs/0006-one-way-folder-sync.md#trust-boundary)
  applies. Node ID checks catch mistakes and do not stop an attacker.

The [RFC scenarios](../rfcs/0006-one-way-folder-sync.md#acceptance-criteria)
define acceptance.
