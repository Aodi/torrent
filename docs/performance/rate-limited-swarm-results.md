# Rate-Limited Production Swarm Results

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Code commits:

- all-swarm upload choker: `231b7ad3`;
- choke-aware request recovery: `ab2ed050`.

## Scenario

- 1 seed and 50 leechers;
- 128 MiB payload, 32 pieces of 4 MiB;
- production connection limits: 30 established and 8 half-open;
- seed upload limit 12.5 MB/s (100 Mbps);
- leecher upload limit 2.5 MB/s (20 Mbps);
- leecher download limit disabled;
- 300-second completion timeout;
- five attempts per compared configuration.

This is loopback with in-process rate limiters. External RTT and packet-loss
shaping still need to be applied for the final production decision.

## Candidate

The upload choker uses round-robin scheduling with 16 upload slots, two
optimistic slots, a one-second round, a one-second minimum service time, and a
four-piece quota. Request stall recovery is set to five seconds.

## Results

| Configuration | Success | t50 | t90 | t100 | Completion Gini | Seed utilization |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| upload choker, no request recovery | 5/5 | 119.19 s | 133.24 s | 152.22 s | 0.040 | 0.858 |
| upload choker + choke-aware recovery | 5/5 | 123.77 s | 134.54 s | 141.01 s | 0.039 | 0.952 |

The candidate reduces median t100 by 7.4 percent and raises median seed
utilization from 85.8 to 95.2 percent. It made no emergency cancellations in the
five runs, so the gain comes from periodically re-driving peers with empty
request queues rather than from cancelling active work.

Seed top-decile upload share was 0.24 in the no-recovery set and 0.23 in the
candidate set. Swarm upload ratio remained effectively 1.00 in both sets.

## Rejected Behavior

The first stall recovery implementation cancelled requests even while the remote
peer was choking us. Under upload-slot rotation this caused repeated cancellation
and retry:

- t100 253.99 seconds;
- seed utilization 43.3 percent;
- 111 stall recoveries in one run.

The final implementation preserves requests while choked. It only cancels when
the peer has unchoked us but makes no useful progress for the configured timeout.

## Decision

Update 2026-11-30: Linux packet-level netem testing in
`linux-netem-results.md` supersedes the timeout choice below. The leading
configuration is now 16 upload slots with ten-second request recovery.

The 16-slot upload choker plus choke-aware five-second request recovery was the
leading experimental configuration from the Windows loopback matrix.

Do not enable it by default yet. Next:

1. Run the same matrix with external 50 ms RTT and representative packet loss.
2. Compare 8 and 16 upload slots at that latency.
3. Add a 10-second recovery set to establish a sensitivity curve.
4. Repeat the target on another machine before changing Breeze defaults.

Raw JSON is in `swarm-production-rated-20261127.jsonl`. Additional choke-aware
four-peer regression runs are in `swarm-stall-evaluation-20261127.jsonl`.
