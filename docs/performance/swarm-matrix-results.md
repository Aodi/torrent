# Swarm Combination Matrix Results

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Fairness metrics commit: `8d98990a`

## Scenario

All configurations used the same reduced sustained scenario:

- 1 complete seed and 4 leechers;
- 4 MiB payload and 256 KiB pieces;
- full leecher mesh through forward fanout 3;
- seed upload limit 1 MiB/s;
- leecher upload limit 512 KiB/s and download limit 2 MiB/s;
- 45-second completion timeout;
- five independent attempts per configuration.

The choker configurations used two upload slots, one optimistic slot, a
one-second round, a two-second minimum service time, and a four-piece quota.
Endgame used a 4 MiB threshold, at most two holders per block, and zero grace.
The adaptive request pipeline used 2 to 64 requests with a two-second target
queue.

## Results

Medians include successful attempts only. Success rate is the primary result.

| Configuration | Success | t50 | t90 | t100 | Gini | Top 10% upload | Seed upload | Duplicates |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| baseline | 2/5 | 9.40 s | 10.01 s | 10.01 s | 0.017 | 0.278 | 10.99 MB | 0 |
| choker | 4/5 | 9.43 s | 11.43 s | 11.43 s | 0.082 | 0.294 | 12.41 MB | 0 |
| endgame | 0/5 | - | - | - | - | - | - | - |
| pipeline | 2/5 | 7.37 s | 8.11 s | 8.11 s | 0.027 | 0.279 | 9.09 MB | 0 |
| pipeline + endgame | 2/5 | 6.48 s | 7.40 s | 7.40 s | 0.033 | 0.298 | 8.38 MB | 507 |
| choker + pipeline + endgame | 5/5 | 8.80 s | 9.88 s | 9.88 s | 0.118 | 0.287 | 10.86 MB | 295 |
| super seeding | 2/5 | 4.73 s | 5.52 s | 5.52 s | 0.050 | 0.297 | 6.51 MB | 0 |
| super seeding + pipeline | 4/5 | 4.90 s | 6.01 s | 6.01 s | 0.052 | 0.305 | 6.96 MB | 0 |

Raw successful-run JSON is in `swarm-matrix-20261127.jsonl`.

## Failure Pattern

Every unsuccessful attempt timed out while one leecher was between approximately
1.6 MiB and 4.0 MiB complete. The stalled leecher was not fixed to one peer or
one piece offset. A typical failure appeared at 4,177,920 of 4,194,304 bytes,
but earlier stalls were also common.

This rules out a simple last-block-only endgame bug. The stronger hypothesis is
an occasional request, unchoke, or peer-state transition that leaves a peer with
no useful outstanding work until timeout.

## Decision

Do not implement a fair upload scheduler yet. In successful runs, the top decile
received 0.278 to 0.305 of seed upload, compared with 0.25 for an even split
across four peers. The current samples do not show persistent bandwidth capture
large enough to justify adding a second scheduler.

Keep all features opt-in. `choker + pipeline + endgame` is the first complete
combination to finish 5/5 attempts, but its duplicate request count and small
sample size are not sufficient for a default change.

The next investigation should compare the request and choking lifecycle against
libtorrent, focusing on cases where a peer becomes interested again, a request
is dropped or cancelled, or the only unchoked peer has no request available.
Only after that no-progress path is eliminated should fairness scheduling be
reevaluated.
