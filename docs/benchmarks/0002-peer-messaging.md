# Peer messaging adoption measurements

[Plan 0002](../plans/0002-peer-messaging.md) · [Raw samples in execution order](0002-peerid.csv)

The integrated hello took about 12% longer at the median than the original
hello in this loopback check. It also allocated **864 more bytes and 11
more objects per exchange**. Those allocations were already present in
step 5, before Storgo switched to `p2p.Call`. Keep the cancellation and
shutdown guarantees and measure a representative workload before adding
connection reuse.

## B1 results

We compared three revisions on one Linux amd64 host on 2026-12-22 with
Go 1.26.12, an AMD EPYC 9V74 and `-cpu=2`. The [benchmark](../../internal/node/hello_test.go)
was byte-for-byte identical across revisions. It runs both nodes in one
process and times a fresh TCP connection, the JSON round trip and an ID
check. It excludes node setup and counts allocations on both sides.

Each cell shows the median followed by the minimum and maximum. The
first series ran five one-second samples per revision in the order below.

| Revision | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Step 1 · original (`02e034f`) | 183834 (147013–231369) | 3359 (3359–3364) | 62 (62–62) |
| Step 5 · shared TCP (`c077259`) | 175375 (148894–225548) | 4223 (4223–4227) | 73 (73–73) |
| Step 6 · public call (`d0aac13`) | 205006 (200232–232353) | 4223 (4223–4227) | 73 (73–73) |

To check for run-order effects we then ran all six orderings twice, with
one fresh benchmark process per sample. The following medians use only
those 12 rounds. In the CSV, each rotated sample number identifies a round.

| Revision | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Step 1 | 168451.5 (120373–260367) | 3362 (3360–3363) | 62 (62–62) |
| Step 5 | 198734.5 (140426–265523) | 4226 (4225–4229) | 73 (73–73) |
| Step 6 | 187985 (130703–260024) | 4226 (4223–4227) | 73 (73–73) |

Step 6 took longer than step 1 in 8 of 12 rounds. It took longer than
step 5 in 5 of 12. The ordering of steps 5 and 6 reversed between series,
so the timing data cannot isolate a consistent cost for switching the
caller. These results describe single calls on this host. They give no
throughput or tail latency estimate for a deployed service.

## Investigating the difference

Separate allocation profiles over 5,000 calls per revision showed extra
work in context deadlines, cancellation propagation, timers and
`sync.OnceFunc`. The [step 3 comparison](../plans/0002-peer-messaging.md#step-3-results)
also shows the increase when the inbound listener gained per-call contexts.
Moving the caller in step 6 shifted JSON work from `readMessage` to
`decodeMessage` with matching allocation counts.

In separate CPU profiles over 20,000 calls, the Linux syscall wrapper
accounted for 56–63% of samples across the three revisions. These profiles
do not establish the cause of the latency difference. Profile runs are
excluded from both tables.

## Reproduce

From the repository root, use a fresh directory and the same Go toolchain
for every revision. Keep the three binaries for the optional profiles.

```sh
set -e
work=$(mktemp -d)
for rev in 02e034f c077259 d0aac13; do
  mkdir "$work/$rev"
  git archive "$rev" | tar -x -C "$work/$rev"
  (cd "$work/$rev" && go test -buildvcs=false ./internal/node -run '^$' \
    -bench '^BenchmarkPeerID$' -benchmem -benchtime=1s -count=5 -cpu=2)
  (cd "$work/$rev" && go test -buildvcs=false -c -o "$work/$rev.test" ./internal/node)
done
```

Use the same shell for the rotated series. Each process prints one sample.

```sh
a=02e034f b=c077259 c=d0aac13
for pass in 1 2; do
  for order in "$a $b $c" "$a $c $b" "$b $a $c" "$b $c $a" "$c $a $b" "$c $b $a"; do
    for rev in $order; do
      echo "$pass $rev"
      (cd "$work/$rev" && "../$rev.test" -test.run='^$' -test.bench='^BenchmarkPeerID$' \
        -test.benchmem -test.benchtime=1s -test.cpu=2)
    done
  done
done
```

For the allocation comparison, profile separately from the timed series.

```sh
for rev in 02e034f c077259 d0aac13; do
  "$work/$rev.test" -test.run='^$' -test.bench='^BenchmarkPeerID$' -test.cpu=2 \
    -test.benchtime=5000x -test.memprofilerate=1 -test.memprofile="$work/$rev.mem"
done
go tool pprof -top -alloc_objects -base "$work/02e034f.mem" \
  "$work/d0aac13.test" "$work/d0aac13.mem"
```
