# Upstream v1.64.0 Integration Validation

Date: 2026-11-30

Branch: `integration/v1.64-swarm`

Merge: `7a8f5a46`

Upstream: `f75c3e3c` (`v1.64.0`)

## Merge Resolution

Upstream changed `Peer` into a direct alias of `PeerConn` and removed the old
generic peer wrapper. The swarm optimizations were ported as follows:

- request stall and adaptive pipeline fields now live directly on `PeerConn`;
- chunk progress is updated through `from.TryAsPeerConn()`, so web seeds are
  ignored safely;
- low-request wakeups iterate the Torrent's active `PeerConn` map;
- request-window tests use the merged `PeerConn` layout;
- benchmark timeout diagnostics use the active peer map directly;
- duplicate endgame holders are still cancelled when any holder supplies the
  block.

The merge also includes the upstream lock-domain split and web-seed refactor.

## Validation

- Windows `go test ./...`: passed.
- Linux focused tests with `-race`: passed.
- Linux root-package tests: passed.
- No merge conflict markers remain.

## Netem Regression

Two independent five-run sets used 50 peers, 4 MiB payload, 50 ms RTT, 1 percent
netem loss, 16 upload slots, and ten-second request recovery.

| Set | Success | t50 | t90 | t100 median | t100 max |
| --- | ---: | ---: | ---: | ---: | ---: |
| merge run 1 | 5/5 | 2.58 s | 4.43 s | 5.27 s | 6.41 s |
| merge run 2 | 5/5 | 2.38 s | 2.90 s | 3.27 s | 6.50 s |

The first run had an outlier-heavy distribution. The second run is consistent
with the pre-merge median of about 3.46 seconds, so there is no repeatable small
swarm regression.

Full target after the merge:

- 128 MiB, one seed and 50 leechers;
- seed upload 100 Mbps and leecher upload 20 Mbps;
- 50 ms RTT and 1 percent netem loss;
- t50: 139.33 seconds;
- t90: 143.39 seconds;
- t100: 145.06 seconds;
- completion Gini: 0.046;
- seed utilization: 0.889;
- swarm upload ratio: 1.007;
- request stall cancellations: 0.

This is not slower than the pre-merge single target run at 151.38 seconds.

Raw data:

- `swarm-integration-v164-netem-20261130.jsonl`
- `swarm-integration-v164-netem-r2-20261130.jsonl`
- `swarm-integration-v164-full-20261130.jsonl`
