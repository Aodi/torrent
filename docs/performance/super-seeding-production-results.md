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
