# Verified transfer validation and benchmarks

[Implementation Plan 0001](../plans/0001-verified-object-transfers.md) ·
[Tech Spec 0001](../tech-specs/0001-verified-object-transfers.md)

## Validation

The baseline uses production code from `200bac7`. The candidate uses
production code through `29824cc`. Later changes cover tests and documentation.
Both versions used the same first-publication fixture from `0482214`.
Measurements were taken on 2026-12-20 on an Apple M1 with eight logical CPUs.

| Check | macOS arm64, Go 1.27.1, APFS | Linux arm64, Go 1.26.12, Docker overlayfs |
| --- | --- | --- |
| Build, vet, normal suite and race suite | Pass | Pass |
| S1–S7 store checks | Pass | Pass |
| N1–N4 peer checks and H1 HTTP/CLI checks | Pass | Pass |
| Mixed-version cases | 8/8 | 8/8 |
| Baseline restart on candidate directory | 8/8 | 8/8 |

The [compatibility test](../../cmd/storgod/compatibility_test.go) exercises
both initiators, both transfer directions (push and fetch), and empty and
binary payloads. Every case starts with fresh roots, checks absence on
the destination, compares downloaded bytes and SHA-256, stops the candidate
and reopens its directory with the old binary. The node ID and object
must survive. The Linux run uses a local container with external networking
disabled. Neither run simulates power loss.

For the macOS package coverage run, the store went from 82.9% to 85.0%,
node from 74.1% to 81.8%, and HTTP from 75.2% to 83.2%. The additional
compatibility harness runs binaries outside the package coverage process.

## Measurements

Each cell gives the median and full range of five independent benchmark
samples. Payloads are 1 MiB. Transfers run over loopback. First publication
creates an empty destination outside each timed iteration. Repeated
reconciliation sends the same payload to the same peer. Local reads can
benefit from filesystem caching. Compare revisions within each environment.

### macOS

| Benchmark | Revision | ns/op | MB/s | B/op | allocs/op |
| --- | --- | ---: | ---: | ---: | ---: |
| ObjectStorePutDuplicate | Baseline | 7831070 (7201336–10259534) | 133.90 (102.21–145.61) | 37486 (37484–37522) | 63 (63–63) |
| ObjectStorePutDuplicate | Candidate | 8225546 (8026792–13229621) | 127.48 (79.26–130.63) | 37438 (37270–37504) | 62 (62–63) |
| ObjectStorePutNew | Baseline | 14068884 (10560891–20557483) | 74.53 (51.01–99.29) | 3718 (3717–3718) | 52 (52–52) |
| ObjectStorePutNew | Candidate | 11827213 (11565828–12366767) | 88.66 (84.79–90.66) | 3670 (3669–3670) | 51 (51–51) |
| ObjectStoreVerify | Baseline | 514215 (508824–589618) | 2039.18 (1778.40–2060.78) | 33512 (33512–33512) | 9 (9–9) |
| ObjectStoreVerify | Candidate | 510602 (508866–527703) | 2053.61 (1987.06–2060.61) | 33512 (33512–33512) | 9 (9–9) |
| ObjectStoreGet | Baseline | 115398 (111311–125890) | 9086.59 (8329.31–9420.26) | 458 (458–459) | 4 (4–4) |
| ObjectStoreGet | Candidate | 109322 (108681–110771) | 9591.62 (9466.19–9648.19) | 457 (456–458) | 4 (4–4) |
| ReconcileFirstPublication | Baseline | 17015879 (16070108–30221764) | 61.62 (34.70–65.25) | 110620 (110117–110643) | 153 (152–153) |
| ReconcileFirstPublication | Candidate | 13858336 (13582112–14413971) | 75.66 (72.75–77.20) | 76053 (75913–76491) | 133 (133–134) |
| Reconcile | Baseline | 10426458 (9715349–16972450) | 100.57 (61.78–107.93) | 142074 (141988–142201) | 154 (154–154) |
| Reconcile | Candidate | 9063580 (8151515–13068432) | 115.69 (80.24–128.64) | 107999 (107869–108141) | 135 (135–135) |

First-publication throughput rose from 61.62 to 75.66 MB/s and median
allocation fell from 110,620 to 76,053 bytes per transfer. Repeated
reconciliation improved from 100.57 to 115.69 MB/s. These are local
measurements, not expected rates for a remote network.

The duplicate local write median fell from 133.90 to 127.48 MB/s. A
second run alternated revisions in ABBA order for five samples each.
The medians were 123.78 and 116.06 MB/s with ranges 44.48–138.46 and
103.03–133.46 MB/s. Both runs favored the baseline on this operation,
although the ranges overlapped. The ordinary duplicate path still stages,
syncs and verifies existing bytes. It performs no extra payload pass, and
the candidate median allocation count dropped from 63 to 62. The cause
of the timing difference remains uncertain. Track this workload separately.

### Linux container

| Benchmark | Revision | ns/op | MB/s | B/op | allocs/op |
| --- | --- | ---: | ---: | ---: | ---: |
| ObjectStorePutDuplicate | Baseline | 2575873 (2347976–3060383) | 407.08 (342.63–446.59) | 36311 (36304–36315) | 51 (51–51) |
| ObjectStorePutDuplicate | Candidate | 2577928 (2473207–2853155) | 406.75 (367.51–423.97) | 36261 (36256–36272) | 50 (50–51) |
| ObjectStorePutNew | Baseline | 3828746 (3199744–5481701) | 273.87 (191.29–327.71) | 2531 (2493–2533) | 40 (40–40) |
| ObjectStorePutNew | Candidate | 3675448 (2356348–5363872) | 285.29 (195.49–445.00) | 2481 (2446–2486) | 39 (39–39) |
| ObjectStoreVerify | Baseline | 510721 (503740–518212) | 2053.13 (2023.45–2081.58) | 33416 (33416–33416) | 9 (9–9) |
| ObjectStoreVerify | Candidate | 533818 (506404–575128) | 1964.29 (1823.20–2070.63) | 33416 (33416–33416) | 9 (9–9) |
| ObjectStoreGet | Baseline | 72462 (70246–74412) | 14470.70 (14091.53–14927.11) | 361 (361–362) | 4 (4–4) |
| ObjectStoreGet | Candidate | 75230 (71725–80114) | 13938.24 (13088.47–14619.38) | 361 (360–362) | 4 (4–4) |
| ReconcileFirstPublication | Baseline | 4558177 (4222980–4975052) | 230.04 (210.77–248.30) | 108521 (108496–108532) | 151 (151–151) |
| ReconcileFirstPublication | Candidate | 3622952 (3418403–3789556) | 289.43 (276.70–306.74) | 74537 (74527–74573) | 132 (132–132) |
| Reconcile | Baseline | 4180065 (4072316–4479183) | 250.85 (234.10–257.49) | 140564 (140552–140588) | 153 (153–154) |
| Reconcile | Candidate | 3556693 (3478942–4280997) | 294.82 (244.94–301.41) | 106677 (106661–106720) | 134 (134–134) |

First publication improved from 230.04 to 289.43 MB/s and used 33,984
fewer bytes per operation at the median. Repeated reconciliation also
improved. Duplicate local writes were nearly unchanged. Local verify and
read throughput medians were about 4% lower with overlapping sample ranges
and unchanged median allocations. Neither operation adds an I/O pass.
Five samples cannot establish the cause of these smaller timing changes.

## Reproduction

From the repository root, use a committed candidate and isolated exports.
The legacy store test clears a relative directory. The benchmark fixture
below is the only file added to the baseline export. Both binaries and
their test roots stay outside normal node data directories.

```sh
set -eu
work=$(mktemp -d)
mkdir "$work/base" "$work/candidate"
git archive 200bac7 | tar -x -C "$work/base"
git archive HEAD | tar -x -C "$work/candidate"
cp "$work/candidate/internal/node/first_publication_test.go" "$work/base/internal/node/"
for revision in base candidate; do
  (cd "$work/$revision" && go build -o "$work/$revision-storgod" ./cmd/storgod)
done
export STORGO_BASELINE_BIN="$work/base-storgod"
export STORGO_CANDIDATE_BIN="$work/candidate-storgod"
(
  cd "$work/candidate"
  go vet ./...
  go build ./...
  go test -count=1 ./...
  go test -race -count=1 ./...
  go test -count=1 -v ./cmd/storgod -run '^TestBinaryCompatibility$'
)
for revision in base candidate; do
  (cd "$work/$revision" && go test ./internal/store ./internal/node \
    -run '^$' -bench . -benchmem -benchtime=1s -count=5) > "$work/$revision.bench"
done
echo "$work"
```

Without the two environment variables, ordinary test runs skip the
mixed-version matrix. When rolling back, stop the candidate before opening
its directory with the baseline. No format migration is required.
