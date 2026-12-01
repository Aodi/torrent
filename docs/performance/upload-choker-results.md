# All-Swarm Upload Choker Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Implementation: `231b7ad3`

## Problem

The 50-leecher production topology exposed peers stuck at zero bytes even when
their connected neighbors held every piece. A representative timeout diagnostic
showed six connections, four to five neighbors with all 32 pieces, but every one
of those neighbors had the stalled leecher choked. The stalled leecher was
interested and had zero outstanding or cancelled requests.

The existing non-seed upload path used a hard upload/download ratio cutoff. Once
early leechers downloaded more than they uploaded by 100 KiB, they stopped
unchoking new peers. With only one seed and a 30-connection torrent limit, this
prevented the swarm from bootstrapping through leech-to-leech distribution.

## Implementation

`ClientConfig.UploadChoker` extends the existing upload-slot state machine to
all torrents. It is disabled by default and leaves `SeedChoker` semantics
unchanged. When enabled, seed and leecher uploads use round-robin slots,
piece quotas, minimum service time, and rotating optimistic slots.

## Small Production Matrix

Configuration:

- 1 seed and 50 leechers;
- 4 MiB payload and 256 KiB pieces;
- production limits of 30 established connections and 8 half-open connections;
- five attempts per optimized configuration;
- no external latency or packet-loss shaping.

| Configuration | Success | t50 | t90 | t100 | Completion Gini | Seed top 10% |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| baseline | 0/5 | - | - | - | - | - |
| upload choker, 4 slots / 1 optimistic | 5/5 | 1.237 s | 1.289 s | 2.028 s | 0.128 | 0.884 |
| upload choker, 8 slots / 2 optimistic | 5/5 | 1.285 s | 1.317 s | 1.335 s | 0.065 | 0.724 |
| upload choker, 16 slots / 2 optimistic | 5/5 | 1.275 s | 1.314 s | 1.325 s | 0.063 | 0.490 |

Four slots leave a roughly one-second tail because completion depends on the
next rotation. Eight and sixteen slots reduce t100 to about 1.33 seconds.
Sixteen slots also cut the seed top-decile upload share from 0.884 to 0.490 for
only a small increase in swarm upload ratio, so it is the better candidate for
this topology.

## Full Production Payload

The original production profile uses 32 pieces of 4 MiB, or 128 MiB per peer.

- baseline, 30-second timeout: 0/5;
- upload choker with 16 slots and 2 optimistic, 300-second timeout: 6/6;
- median t50: 6.083 seconds;
- median t90: 7.393 seconds;
- median t100: 7.625 seconds;
- completion Gini: 0.177;
- seed top-decile upload share: 0.419;
- swarm upload ratio: 1.0055;
- request stall recoveries: 0.

The baseline failures stalled at zero bytes. Their diagnostics show that the
request-stall watchdog alone cannot help when the peer is choked by every
data-holding neighbor: that condition has no outstanding request to time out.

## Decision

Keep `UploadChoker` disabled by default. The 16-slot, two-optimistic,
one-second rotation is the leading experimental profile for the target
few-seeds/many-leechers scenario.

The result is loopback-only and the seed has no external bandwidth cap. Before
enabling it for Breeze, rerun the full payload with the target 100 Mbps seed
limit, 20 Mbps leecher upload limit, and external RTT/loss shaping. Compare 8 and
16 slots, and confirm that extra optimistic slots do not materially increase
duplicate or wasted upload traffic.

Raw successful-run JSON is in `swarm-production-stall-20261127.jsonl`.

## Reciprocal Leecher Scheduling Revision

Date: 2026-12-01

A reciprocal mode was added for leechers. It prioritizes peers that recently
provided useful download data, while retaining quota hysteresis and optimistic
slots. Role-aware mode maps seeds back to round-robin.

Five measured `128 MiB x 50` in-process runs produced:

| Mode | t50 | t90 | t100 | Gini |
| --- | ---: | ---: | ---: | ---: |
| round-robin | 6.66 s | 7.53 s | 8.03 s | 0.159 |
| role-aware | 6.81 s | 7.32 s | 7.62 s | 0.175 |

This suggested a roughly 5% t100 improvement but a slightly worse median and
fairness. A same-binary full-stack `128 MiB x 50` comparison did not reproduce
the benefit:

| Mode | t50 | t90 | t100 |
| --- | ---: | ---: | ---: |
| round-robin | 29.34 s | 31.97 s | 32.55 s |
| role-aware | 33.31 s | 35.72 s | 36.30 s |

Role-aware was about 12% slower at t100 in the full production topology. It
remains an opt-in experimental mode; the production default stays round-robin.
The likely issue is that strict reciprocity underuses peers that become useful
after the one-second accounting boundary. Future work should combine reciprocity
with piece utility rather than use download-rate ranking alone.
