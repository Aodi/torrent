# Super Seeding Production Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Implementation baseline: `231b7ad3`

## Small Production Swarm

Configuration:

- 1 seed and 50 leechers;
- 4 MiB payload and 256 KiB pieces;
- production connection limits of 30 established and 8 half-open;
- upload choker: 16 slots, two optimistic, one-second rotation;
- super seeding: two pieces per peer, exit after one replica;
- choke-aware five-second request recovery;
- five attempts.

Result: 5/5 completed.

| Metric | Super seeding | Normal upload choker |
| --- | ---: | ---: |
| t50 | 1.305 s | 1.275 s |
| t90 | 1.331 s | 1.314 s |
| t100 | 1.349 s | 1.325 s |
| swarm upload ratio | 1.032 | 1.038 |
| seed upload | 34.39 MB | 34.58 MB |

Super seeding did not improve the small target matrix. Its completion time was
about 1.8 percent slower and seed upload was effectively unchanged.

## Full Production Payload

The 128 MiB case failed. A 120-second attempt did not complete. A diagnostic
30-second attempt reported leecher 49 at zero bytes:

- four connected peers;
- only one peer held data, and it held two pieces;
- that data-holding peer was choking the stalled leecher;
- the other three neighbors held no pieces.

The normal upload choker completes the same 50-peer small matrix 5/5 and the
128 MiB loopback payload consistently in about 7.6 seconds. Therefore the
failure is specific to combining the current experimental super-seeding
assignment with a topology where the seed has a 30-connection limit and many
peers depend on leech-to-leech propagation.

## Allocator Revision

Date: 2026-11-30

The allocator was revised after the full-payload failure:

- each piece has at most one active seed assignment in Torrent-wide state;
- a peer Have/Bitfield globally releases the piece assignment;
- disconnects requeue undelivered assignments;
- lease expiry returns stalled assignments to the pool and temporarily deprioritizes the peer;
- interested peers are selected before uninterested peers;
- Fast peers receive one `HaveAll` on exit, while non-Fast peers drain Have messages in bounded batches;
- invalid non-Fast requests are rejected by choking rather than being silently ignored;
- super seeding exits after a bounded bootstrap coverage or after the replica-seed threshold.

The deterministic `128 MiB`, 50-leecher, 30-connection regression that previously
stalled at zero bytes completed in 30.8 seconds on the local loopback benchmark.
The focused test is gated by `TORRENT_SWARM_SUPER_SEEDING_128M=1` so normal test
runs remain fast. The standard suite also includes a 50-peer connection-limit test.

### Full Breeze 1 GiB Result

A complete BreezeHub, Chihaya, one-seed, 50-Agent run with a `1 GiB` fixture
completed all 50 downloads with matching SHA-256 hashes. The seed reported
`super_seeding=true`. The single run took `t50=493.98s`, `t90=522.25s`, and
`t100=523.85s`.

Compared with the earlier normal-seeding full-stack run under the same
connection and upload-choker settings, completion was about 24% slower, but
leecher upload volume increased by about 98% and wasted bytes fell to 396.7 MiB
from 666.5 MiB. This confirms the repaired implementation's stability and
traffic-distribution behavior, not a throughput win. The 1 GiB measurement is a
single local full-stack run rather than a multi-run production benchmark.

## Decision

Keep super seeding opt-in and do not include it in the recommended production
combination yet.

The current implementation is useful as a small-swarm experiment, but it needs a
large-swarm piece-assignment strategy before it can be considered ready:

1. ensure seed-connected peers collectively expose all pieces without sparse
   isolated components;
2. refresh assignments on peer-interest changes, not only on Have messages;
3. test exit thresholds of one and three replica peers under the production
   connection limit;
4. compare against normal seeding with identical upload slots and request
   recovery settings.

Raw successful rows are in `swarm-super-production-20261127.jsonl`.
