# One-way folder sync verification

**Result.** Every scenario of [RFC 0006](../rfcs/0006-one-way-folder-sync.md#acceptance-criteria)
has a passing test on Linux. A file saved on A with B off reached B's folder
after B returned, and A showed `saved` only after the receipt. No test lost a
local edit.

**Not covered.** No user has tried it. The five-person trial is on hold until the
[desktop pilot](../ROADMAP.md#v09--desktop-pilot).

## Scenarios

| Scenario | Tests |
| --- | --- |
| Outage with a real PDF | `TestFolderSyncAfterOutageAndConflict` in [cmd/storgod](../../cmd/storgod/folder_test.go) and `make docker-e2e-folder` |
| New and reverted content | `TestCycleDeliversEachRevisionOnce` in [cycle_test.go](../../internal/folder/cycle_test.go) and `TestScanRecordsRevertedContentAsNewRevision` in [scan_test.go](../../internal/folder/scan_test.go) |
| Local edit on B | `TestFolderSyncAfterOutageAndConflict`, `make docker-e2e-folder` and `TestSaveKeepsBothVersionsOnce` in [save_test.go](../../internal/folder/save_test.go) |
| Edit during replacement | `TestSaveKeepsEditMadeBeforeTheSwap` in save_test.go and `TestCrashAfterSwapKeepsLocalEdit` in [recover_test.go](../../internal/folder/recover_test.go) |
| Old revision | `TestCycleNeverGoesBackwards` in cycle_test.go |
| Failed folder write | `TestFolderSyncReportsFailedWrite` in cmd/storgod, `make docker-e2e-folder` and `TestSaveReportsReadOnlyFolderUntilItIsWritable` in save_test.go |
| Crash points | `TestCrashDuringDelivery` in recover_test.go kills a child process at five points for a new file, a replacement and a conflict. `TestLostReceiptIsSentAgainAfterRestart` covers a restart around the receipt. |
| Lost receipt | `TestLostReceiptIsSentAgainAfterRestart` in cycle_test.go and `TestConfirmKeepsFinalOutcome` in [source_test.go](../../internal/folder/source_test.go) |
| Unstable and large files | `TestScanSkipsFileThatIsStillChanging`, `TestScanDetectsReplacementDuringCopy` and `TestScanAppliesSizeLimit` in scan_test.go, and `TestCycleContinuesAfterOneFileFails` in cycle_test.go |
| Ignored files | `TestScanCountsWhatItSkips` in scan_test.go. A never lists the file, so B never touches its own. |
| Hostile paths | `TestValidPath` in [path_test.go](../../internal/folder/path_test.go), `TestDecodeFolderPage` in [peer](../../internal/node/peer/folder_test.go) and `TestSaveBlocksUnsafeDestination` in save_test.go |
| Deletions | `TestFolderSyncAfterOutageAndConflict` for A and `TestDeletedDestinationWaitsForNewRevision` in cycle_test.go for B |
| Lost index | `TestCycleStopsForAnotherSource` in cycle_test.go, `TestAcceptNewFolderIDKeepsLocalEdits` in [status_test.go](../../internal/folder/status_test.go) and `TestSyncStatusAndAccept` in [httpapi](../../internal/httpapi/folder_test.go) |
| Compatibility | `TestFolderCompatibility` in cmd/storgod |

## Checks

These ran on 2026-12-26 on Linux/amd64 with Go 1.27.5.

| Check | Result |
| --- | --- |
| `go vet ./...`, `go test ./...`, `go test -race ./...` and `make build`, the parts of `make check` | Passed |
| `internal/folder`, `internal/node`, `internal/httpapi` and `cmd/storgod` with `-race` as an unprivileged user | Passed. As root, the permission tests skip themselves. |
| `make lint` with golangci-lint 2.16.0, `make sqlc-check`, `make agents-check` | Passed |
| `make docker-e2e`, `make docker-e2e-replication`, `make docker-e2e-folder` | Passed, see [Docker](#docker) |
| `TestBinaryCompatibility`, `TestPullCompatibility`, `TestFolderCompatibility` against [29913d8](https://github.com/rafaelmgr12/storgo/tree/29913d8) | Passed |
| `TestPeerIDCompatibility` | Not run. It needs a separate peer binary. |
| `govulncheck` | No reachable vulnerability. `make vuln` could not reach `vuln.go.dev`, so the same version read the database from `storage.googleapis.com/go-vulndb`. |
| The [guide](../v0.6.md) | Followed on one computer: setup, delivery, an edit while running and a lost index. The edit arrived after 58 seconds. |

### After the recovery fixes and golang-migrate

Fixes to staged edits and receipts ([#157](https://github.com/rafaelmgr12/storgo/pull/157),
[#158](https://github.com/rafaelmgr12/storgo/pull/158),
[#159](https://github.com/rafaelmgr12/storgo/pull/159)), the
[new migration runner](../rfcs/0008-golang-migrate.md) and a shutdown fix
([#174](https://github.com/rafaelmgr12/storgo/pull/174)) came after the checks
above. These ran on 2026-12-28 against
[654e7ce](https://github.com/rafaelmgr12/storgo/tree/654e7ce) on Linux/amd64 with
Go 1.27.5.

| Check | Result |
| --- | --- |
| `go vet ./...`, `go test ./...`, `go test -race ./...` and `make build`, the parts of `make check` | Passed |
| `make agents-check` | Passed |
| `make sqlc-check` with sqlc 1.31.1 | Passed |
| `make lint`, `make vuln` and `make check` on macOS | Passed in CI. Lint and vulnerabilities ran on Linux. |
| `TestBinaryCompatibility`, `TestPullCompatibility`, `TestFolderCompatibility`, `TestPeerIDCompatibility` against [29913d8](https://github.com/rafaelmgr12/storgo/tree/29913d8) | Passed. `TestPeerIDCompatibility` ran from the new node to the old one only. |
| `TestFolderUpgradeCompatibility` against [ff56765](https://github.com/rafaelmgr12/storgo/tree/ff56765) | Passed |
| `TestMigrationRunnerCompatibility` against [b131d3a](https://github.com/rafaelmgr12/storgo/tree/b131d3a) | Passed |
| The three permission tests that skip themselves as root | Passed as an unprivileged user |
| `make docker-e2e`, `make docker-e2e-replication`, `make docker-e2e-folder` | **Not run.** No Docker daemon was available. |

### macOS

`make check` [passed in CI on macOS](https://github.com/rafaelmgr12/storgo/actions/runs/51938691042)
for the complete feature. The next run found a race that Linux had not shown.
The status read its counts and its files in separate queries, and a receipt
arrived in between. Both roles now read them in one transaction, and
`TestSourceStatusReadsOneMoment` and `TestDestStatusReadsOneMoment` in
[status_test.go](../../internal/folder/status_test.go) cover it.

### Docker

The test network requires a proxy that build containers cannot use. A local
`golang:1.26-alpine` image therefore carried the modules, already verified
against `go.sum`, with `GOPROXY=off`. The repository's Dockerfile was used
without changes. This run does not cover its module download.

## Measurements

Intel Xeon at 2.60 GHz with four threads, on the idle test computer. Source and
destination shared one process, so **network time is excluded**. The files held
a few bytes each. Values are means of 20 runs.

| Unchanged files | Startup scan | Later scan | Cycle on B | Page requests |
| ---: | ---: | ---: | ---: | ---: |
| 256 | 33 ms | 22 ms | 8 ms | 1 |
| 4,096 | 534 ms | 324 ms | 115 ms | 16 |

A startup scan reads every file, so large files take longer. With 30 seconds
between runs, 4,096 unchanged files need no optimization yet.

Fifty edits of a 10 MB file used **500 MB on A and 500 MB on B**, as the
[RFC predicted](../rfcs/0006-one-way-folder-sync.md#alternatives-and-tradeoffs).

Reproduce both with these commands.

```sh
go test ./internal/folder -run '^$' -bench UnchangedFolder -benchtime=20x -benchmem
go test ./internal/folder -run '^$' -bench DiskUse -benchtime=1x
```
