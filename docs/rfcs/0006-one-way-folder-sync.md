# RFC 0006 — One-way folder sync

| Field | Value |
| --- | --- |
| Status | Accepted in [#119](https://github.com/rafaelmgr12/storgo/pull/119). |
| Milestone | `storgod` [v0.6](../ROADMAP.md#v06--one-way-folder-sync) |
| Baseline | [Storgo at 77c9419](https://github.com/rafaelmgr12/storgo/tree/77c94192a9a8c800dec034814f9dadf3b6d9ee6e) |
| Decision | Track a revision for each path on A. Let B pull, save each file safely and send a receipt to A. |

## What changes for the user

The user picks one folder on laptop A and one on desktop B. Files saved on
A appear on B under the same relative path, with no upload or `share` per
file. A then answers the question from the
[product vision](../product/vision.md#the-first-question-to-answer):
*can I close the laptop?*

| A shows | Meaning |
| --- | --- |
| Waiting | B has not confirmed this revision. Keep A online. |
| Blocked | B reported that it cannot save the file, with a reason such as a full disk. |
| Saved | B wrote this revision to its folder. |
| Both versions kept | The file on B had local edits. B kept them and saved A's version beside them. |
| Not synced | A skipped the file. It is too large, unreadable, still changing or has an unsupported name. |

Every answer names a revision and the time of A's last completed scan. An
edit made after that scan is not covered. **A never shows "Saved" without a
receipt from B.** Both computers must be online together to transfer data.
Edits on B stay on B, and deletions on either side are not propagated.

## Why v0.5 is not enough

The [v0.5 catalog](0003-pull-based-object-replication.md) lists object IDs.
An ID identifies bytes, so it cannot say which file they belong to or which
of two versions is newer. If a file goes from X to Y and back to X, B already
holds X and would do nothing. A also never learns what B received.

## Proposed decision

```mermaid
sequenceDiagram
    participant F as Folder on A
    participant A as Node A
    participant B as Node B
    participant D as Folder on B
    A->>F: Scan and copy stable files to the object store
    A->>A: Commit path, revision and object ID
    B->>A: Request folder entries
    A-->>B: Path, revision, object ID and size
    B->>A: Get missing object
    A-->>B: Object bytes
    B->>B: Verify and store the object
    B->>D: Save the file or keep both versions
    B->>B: Commit the outcome
    B->>A: Receipt for path, revision and object ID
    A->>A: Commit the receipt
```

### 1. A records a revision for each path

A scans at startup and 30 seconds after each scan ends. The startup scan
reads every file. Later scans read only files whose size or modification
time changed, so an edit that preserves both waits for the next restart.

1. Treat a file as stable when its size and modification time match across
   two observations and again after the copy. Otherwise retry on the next
   scan. A program that pauses halfway through a write can still look stable.
   Its final bytes become a later revision.
2. Copy the bytes into the object store before committing the entry. B then
   reads an immutable object even if the user edits the file.
3. Give each path its own revision, starting at 1. Increase it only when the
   object ID changes. Compare revisions, never clocks.
4. If a file disappears, stop listing it but keep its last revision number.
   If the root itself is missing, fail the scan and change nothing.

Create a random **folder ID** with the index. If A loses its index, revisions
restart at 1 under a new folder ID. B binds to the first folder ID it sees and
stops with an error if it changes. The operator must confirm the new one.

### 2. Keep folder state apart from the shared catalog

Store folder state in a new SQLite file, `folder.db`, on each node. Folder
objects do not enter `shared_objects`, so a v0.5 puller does not receive them
and `share` keeps its meaning. `catalog.db` also keeps its schema. A v0.5
binary can therefore open it after a rollback, although its
[migration check](../../internal/sqlitedb/migrate.go) rejects newer schemas.

Configuring the folder is the explicit selection. It covers every regular
file inside it, hidden files included, except for a short fixed list that A
ignores: `.DS_Store`, `._*`, `~$*`, `.~lock.*#` and `.*.swp`. Operating systems
and editors create these files on their own, and syncing them would cause
conflicts the user cannot explain. A's status shows how many files it ignored.
Configurable rules can wait for evidence from the trial.

Files that B receives are never advertised again.

### 3. B pulls entries and applies newer revisions

B polls A as in v0.5, one page and one object at a time. Two new peer
requests carry folder pages and receipts. Existing messages stay unchanged.
An older node answers `unknown request`, which B reports as unavailable.

B checks the expected node ID and folder ID on each page. For each path it
compares A's revision with the last one it handled.

- **Higher:** fetch the object if needed and save the file.
- **Equal with the same object ID:** do nothing. Resend an unacknowledged receipt.
- **Lower, or equal with another object ID:** never apply it. Report that A's
  history went backwards, for example after restoring an old backup.

### 4. B saves files without losing local edits

B compares the destination file with the previous version it delivered.

| Destination file | Action | Outcome |
| --- | --- | --- |
| Missing | Create it without replacing a file that appears meanwhile. | Saved |
| Same bytes as the new revision | Leave it. This also covers a crash after saving. | Saved |
| Same bytes as the previous delivery | Replace it atomically. | Saved |
| Anything else | Leave it and write the new revision beside it. | Both versions kept |

The conflict copy gets a predictable name that includes the revision, such as
`report.storgo-conflict-r3.pdf`. A replay finds the existing copy instead of
making another. If different bytes already use that name, report the path as
blocked. To resolve a conflict, the user keeps the wanted version under the
original name. If it matches A's version, later revisions replace it normally.
If it is the local edit, each later revision creates another conflict copy.

A file deleted on B stays deleted until A records a newer revision.

**Closing the race with an editor.** A user can save between the comparison
and the replacement. A plain rename would discard that edit. Instead, stage
the new file on the same filesystem, swap the two names atomically and check
the bytes that came out. If they are not the previous delivery, keep both
versions. After a crash, check any file left in staging the same way before
removing it. If the filesystem cannot swap, report the path as blocked. A program
that keeps the old file open can still write to it after the check. This
milestone does not solve that case.

Files in the folder are copies, never hard links to stored objects. Otherwise
an edit would corrupt the object.

### 5. Paths from A are untrusted input

Accept relative, slash-separated UTF-8 paths up to 1,024 bytes. Reject empty,
`.` and `..` components, control characters and names reserved by Storgo.
Open destination files through Go's `os.Root` and refuse symlinks in any
component. Skip symlinks and special files on A.

Names that differ only by case can collide on macOS. The second one finds an
unknown file and becomes a conflict, so neither is overwritten. Reject at
startup a folder that contains the data directory or sits inside it.

### 6. A receipt means the file is durable on B

B syncs the file and its directory, commits the outcome and only then sends
the receipt. It resends until A acknowledges it, including after a restart.
A lost receipt leaves A showing "Waiting", which is safe. B also reports a
blocked path, but keeps trying to save it on each cycle.

A accepts a receipt only from the configured node ID and for a path, revision
and object ID it recorded. Repeating one has no effect. A receipt for
revision 2 never marks revision 3 as saved. A shows the time it recorded the
receipt. The receipt describes a past event, so B's user may have changed or
deleted the file since.

## Trust boundary

**Use test data on a trusted network, with independent backups.** Node IDs
catch configuration mistakes but [do not authenticate](../v0.5.md) peers.
An attacker on the network could impersonate A and write files inside B's
folder, or forge a receipt. File names also become visible to anyone who can
reach the peer port or the HTTP API. Authentication belongs to
[v0.7](../ROADMAP.md#v07--secure-pairing). Do not log paths.

## Configuration and compatibility

Both roles are off by default. A needs its folder and B's node ID. B needs its
folder and A's address and node ID. Allow one role and one folder per node.
The specification will name the settings, the wire messages and a status
command for the CLI and HTTP API.

Manual transfers and v0.5 replication keep working. To roll back, remove the
new settings first, because older binaries reject unknown keys in
[config.yaml](../../internal/config/config.go). Delivered files are ordinary
files and stay in place.

## Alternatives and tradeoffs

| Option | Consequence |
| --- | --- |
| Add paths to the v0.5 catalog | One index, but v0.5 pullers would receive folder files and a rollback could not open the database. |
| Let A push files to B | A gets the result at once. It also needs B's address and a second retry mechanism next to the v0.5 pull. |
| Publish the folder as one manifest object | Gives a consistent snapshot. It still needs a mutable pointer, receipts per file and a rewrite on each change. |
| Serve files directly from A's folder | Saves disk space. The bytes can change during a transfer, so they may no longer match the listed ID. |
| Move B's edited file aside | A's version gets the original name, but the user's own file moves without warning. |
| Set the old file aside, then link the new one | Uses only the standard library. The file is missing for a moment, or until restart after a crash. |

**Main cost: disk space.** A stores every version it records, and B stores
every version it receives. Storgo has no garbage collection, so 50 synced edits
of a 10 MB file take about 500 MB on each node. Accept this for the trial, which
uses test files. Garbage collection first would delay it and could delete bytes
that are still needed. Decide on cleanup in a separate RFC before
recommending folder sync for everyday files.

Each cycle also reads the whole entry list, in pages. Measure that cost before
optimizing it.

## Acceptance criteria

| Scenario | Required result |
| --- | --- |
| Outage with a real PDF | With B off, save a PDF on A and restart A. Start B. The digests match, and A shows "Saved" only after B's receipt. |
| New and reverted content | Save X, Y and X again, waiting for each delivery. B ends with X at revision 3. |
| Local edit on B | Edit the file on B and then on A. Both versions exist on B, and A shows "Both versions kept". Restarting B adds no copy. |
| Edit during replacement | Change the destination between the comparison and the swap. The edit survives. |
| Old revision | Deliver revision 3, then offer revision 2. The file does not change and B reports the problem. |
| Failed folder write | Make the folder read-only after B stores the object. A shows "Blocked". Restore access and the next cycle saves the file. |
| Crash points | Kill B before and after the swap, the commit and the receipt. After restart there is one correct file, no duplicate conflict and no false "Saved". |
| Lost receipt | Drop the acknowledgement. B resends and A records one receipt. |
| Unstable and large files | A file that keeps changing and one of 64 MiB plus one byte are "Not synced". Other files arrive. |
| Ignored files | Put a `.DS_Store` with different bytes in each folder. Neither changes and no conflict appears. A counts one ignored file. |
| Hostile paths | Offer `../x`, `/x`, a control character and a path through a symlink. Nothing is written outside the folder. |
| Deletions | Delete a file on either side. The other copy stays. |
| Lost index | Delete `folder.db` on A. B stops and changes no file until the operator confirms. |
| Compatibility | Pair each role with a v0.5 node. Folder sync reports unavailable, and manual and catalog transfers still work. |

The five-person trial in the roadmap closes the milestone. A false "Saved" or
a lost edit stops the rollout.

## Open question

**Does the atomic swap work on macOS?** A small check on Linux succeeded with
`renameat2`. The `golang.org/x/sys` version in `go.mod` has no macOS wrapper.
Prove it in CI before approving the specification. If it fails, reconsider
setting the old file aside.

## Out of scope

Two-way sync, propagated deletions, renames as a single operation, empty
folders, permissions, timestamps, configurable ignore rules, garbage
collection, several folders or destinations, Windows,
file system notifications, files above 64 MiB, authentication and a graphical
interface.
