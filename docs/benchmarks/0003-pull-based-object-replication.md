# Pull replication verification

**Pilot result.** B recovered ten selected objects, preserved a local
sentinel and never fetched A's unselected object. The next unchanged scan
made one catalog request and zero object requests. The
[operator guide](../v0.5.md) reproduces this flow with a single file.

**Release checks complete.** The [standard Docker build](#standard-docker-build)
passed on Linux. The complete `make check` target passed in CI on
[macOS arm64](https://github.com/rafaelmgr12/storgo/actions/runs/51786326902/job/160097187696)
with Go 1.26.12 and on
[Linux](https://github.com/rafaelmgr12/storgo/actions/runs/51786326902/job/160097187358).
CI skips the binary compatibility tests, which need separate binaries. The
[functional checks](#functional-checks) record their earlier results.

## Reproduce

The runtime under test is [5908817](https://github.com/rafaelmgr12/storgo/tree/59088173e4e0cf5f853c3165717fdfc03a9acde3)
with the tests in this change. Baseline binaries use
[9764511](https://github.com/rafaelmgr12/storgo/tree/976451195437cc8dfcdb605ab5a66da757ec39dc).
The intervening plan commit only changes documentation.

From the candidate checkout on Linux/amd64, Go 1.26.12, with
`GOFLAGS=-buildvcs=false` and `GOTOOLCHAIN=local`, the following passed.

```sh
go mod verify
CGO_ENABLED=0 go build ./...
make check
go test -count=1 -v ./internal/node -run '^TestPull'
go test ./internal/node -run '^$' -count=1 \
  -bench '^BenchmarkPullWarm$' -benchtime=3x -benchmem
```

`go test ./...` also passed on Go 1.21.5. The module minimum is unchanged.
`modernc.org/sqlite` v1.34.5 declares Go 1.21. Linux and macOS CI for the
runtime changes passed on [catalog](https://github.com/rafaelmgr12/storgo/actions/runs/51219891693),
[publication](https://github.com/rafaelmgr12/storgo/actions/runs/51219982845)
and [pull](https://github.com/rafaelmgr12/storgo/actions/runs/51220389333).

## Functional checks

| Scenario | Observed result |
| --- | --- |
| [SQLite selection](../../internal/catalog/catalog_test.go) | The continuation query uses an indexed range. Tests cover the size boundary, lock contention, commit interruption, invalid database, startup checks across batches, restored bytes and changes on both sides of the cursor. |
| [Publication](../../internal/httpapi/handler_test.go), [peer frames](../../internal/node/catalog_test.go) and [page validation](../../internal/node/peer/protocol_test.go) | Disabled routes return 404. Repeated changes preserve bytes. Fragmented input succeeds. Invalid pages and unexpected identities are rejected. Two full pages exclude a local upload. |
| [Scheduling](../../internal/replication/manager_test.go), [shutdown](../../internal/node/pull_test.go) and [header checks](../../internal/node/peer/transfer_test.go) | Immediate startup, one wait per cycle, no wait between pages. Cancellation releases blocked sockets. Source changes and invalid payloads do not publish bad data. |
| [Outage](../../internal/node/pull_test.go) | A reopened with the same address and identity. B stayed ready with A offline. B verified all ten recovered digests. A separate CLI run kept B alive across A's restart and observed `unavailable`, one receipt and then zero receipts at 30-second intervals. |
| [Interruption](../../internal/node/pull_integration_test.go) | Dropping page two or truncating object one left 256 valid objects out of 257. After restart B fetched just one. A local lookup failure issued no download. A concurrent manual write preserved valid bytes. |
| [Compatibility](../../cmd/storgod/compatibility_test.go) | All eight transfer cases, both [identity directions](../../cmd/storgod/peerid_compatibility_test.go) and rollback passed without skips using the [binary commands](../plans/0003-pull-based-object-replication.md#build-and-compatibility-checks). Legacy and disabled sources yielded `unavailable` with zero receipts. Manual push, fetch and reconcile worked in both cases. |

The [TCP observer](../../internal/node/pull_integration_test.go) counts
requests at the source, including attempts that could hit an existing
object. Every initial destination was empty. The observer delegates page
and object replies to the production handlers.

| Shared IDs | 0 | 1 | 255 | 256 | 257 | 512 | 513 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Pages per scan | 1 | 1 | 1 | 1 | 2 | 2 | 3 |
| First scan downloads | 0 | 1 | 255 | 256 | 257 | 512 | 513 |
| Second scan downloads | 0 | 0 | 0 | 0 | 0 | 0 | 0 |

## Warm loopback measurements

AMD EPYC 9V74, three Go execution threads available, temporary directories
on overlay storage. Both stores already held identical small decimal strings.
One warm-up preceded three measured scans per size. The timed operation
includes reopening B, starting the listener, scanning A, decoding the summary
and closing B. A's separate single reopen includes verifying its selected
objects. The observer and both nodes share a process.

| IDs | Pages | Object calls | Mean scan | Bytes allocated/scan | Allocations/scan | A reopen |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 256 | 1 | 0 | 2.44 ms | 323,842 | 2,833 | 24.36 ms |
| 512 | 2 | 0 | 4.11 ms | 644,010 | 5,623 | 39.02 ms |
| 4,096 | 16 | 0 | 37.77 ms | 4,769,592 | 44,577 | 173.0 ms |

Total allocations grow with page decoding and local opens. The manager
keeps one page and the cursor as it advances. These samples measure
cumulative allocation, with no estimate of peak memory or large-file
throughput. Source verification cost also depends on the total byte count.

## Docker

The default Alpine build failed TLS certificate verification while
downloading modules from `proxy.golang.org`. A separate checkout with the
same production sources passed the isolated `make docker-e2e` walkthrough
after `go mod verify` and `go mod vendor`. To stay within the local storage
budget the temporary build stage used a single `COPY . .` in place of
the individual source copies and included `vendor/`. The CGO-disabled
build command, runtime image, Compose configuration and test script stayed
unchanged. This validates the container runtime and manual operations.
The [standard build](#standard-docker-build) later covered the repository
Dockerfile and its dependency download path.

### Compose workflow follow-up

The [Compose plan](../plans/0003-compose-replication.md) adds a separate
`make docker-e2e-replication` check. On Linux, both this check and
`make docker-e2e` passed with the daemon from `06a7091` compiled on the
host after `go mod verify` using `CGO_ENABLED=0 go build ./cmd/storgod`.
A temporary Dockerfile copied that binary into the same Alpine runtime
stage. The standard build still failed certificate verification at the
Go proxy.

With A offline, B remained ready and reported `unavailable`. After A
returned, B received only the selected object. Recreating B after unsharing
preserved its ID and bytes, and the new scan saw an empty catalog. The
manual Compose project stayed up during both isolated checks. Two repeated
runs encountered host port collisions in RootlessKit. The isolated projects
cleaned up on failure and a subsequent run passed.

### Standard Docker build

On 2026-12-25, `make docker-e2e` and `make docker-e2e-replication` passed on
Linux/amd64 at [89d5116](https://github.com/rafaelmgr12/storgo/tree/89d5116)
with the unmodified Dockerfile and Docker 29.10.2. The build downloaded its
modules from `proxy.golang.org`. The test network intercepts TLS, so the local
`golang:1.26-alpine` image also carried that network's CA certificate.
Certificate verification stayed on. `make check` passed on the same commit.
