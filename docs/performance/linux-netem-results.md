# Linux Packet-Level Netem Results

Date: 2026-11-30

Branch: `perf/swarm-transfer`

Host: devbox, Linux 5.15, 8 vCPU, loopback TCP.

## Method

`scripts/linux-swarm-netem.sh` applies one-way delay and packet loss to the
loopback interface and always removes the qdisc on exit.

A 25 ms one-way delay measured approximately 50 ms RTT with `ping`. A 1 percent
netem loss on loopback measured about 3 percent end-to-end loss in a 100-packet
sample. The benchmark used its compiled test binary, with DHT, PEX, trackers,
uTP, and IPv6 disabled.

Each configuration used one seed and 50 leechers, production connection limits,
16 upload slots with two optimistic slots unless noted, one-second rotation, and
five attempts.

## Small Matrix, 50 ms RTT, No Loss

| Configuration | Success | t100 min | median | max | Gini |
| --- | ---: | ---: | ---: | ---: | ---: |
| 16 slots, no recovery | 5/5 | 2.51 s | 2.68 s | 6.78 s | 0.13 |
| 16 slots, 5-second recovery | 5/5 | 2.64 s | 3.87 s | 6.87 s | 0.17 |
| 16 slots, 10-second recovery | 5/5 | 2.59 s | 3.21 s | 3.59 s | 0.11 |
| 8 slots, 5-second recovery | 5/5 | 2.99 s | 3.39 s | 3.70 s | 0.12 |
| 8 slots, 10-second recovery | 5/5 | 2.97 s | 3.52 s | 3.72 s | 0.14 |

The no-recovery configuration has the best median but an outlier more than twice
the median. Sixteen slots with 10-second recovery has the best worst case.

## Small Matrix, 50 ms RTT, 1 Percent Netem Loss

| Configuration | Success | t100 min | median | max | Gini |
| --- | ---: | ---: | ---: | ---: | ---: |
| 16 slots, no recovery | 5/5 | 2.99 s | 3.40 s | 4.84 s | 0.11 |
| 16 slots, 5-second recovery | 5/5 | 2.92 s | 3.08 s | 4.47 s | 0.11 |
| 16 slots, 10-second recovery | 5/5 | 3.16 s | 3.46 s | 4.98 s | 0.13 |
| 8 slots, 5-second recovery | 5/5 | 3.15 s | 3.67 s | 5.04 s | 0.16 |

Baseline without upload choker or request recovery completed 0/5 attempts under
the same network conditions. Every failure stopped at zero bytes; diagnostics
showed interested peers whose data-holding neighbors were all choking them.

## Full Production Payload

Scenario: 128 MiB, 100 Mbps seed upload, 20 Mbps leecher upload, unlimited
download, 50 ms RTT, 300-second timeout.

| Loss | Recovery | t50 | t90 | t100 | Seed utilization | Swarm ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 0% | 5 s | 117.41 s | 149.19 s | 162.75 s | 0.730 | 1.0074 |
| 0% | 10 s | 110.91 s | 137.73 s | 142.03 s | 0.897 | 1.0037 |
| 1% | 5 s | 127.47 s | 144.09 s | 160.98 s | 0.664 | 1.0037 |
| 1% | 10 s | 119.96 s | 145.24 s | 151.38 s | 0.842 | 1.0039 |

The 10-second recovery wins the full target in both no-loss and loss runs. It
also gives the best small-matrix worst case at zero loss. Therefore the current
leading experimental configuration is:

- `UploadChoker`: round-robin, 16 slots, 2 optimistic slots, 1-second round,
  1-second minimum service, 4-piece quota;
- `RequestStallTimeout`: 10 seconds.

## Validation

- Linux root package tests passed.
- Focused request/choker/swarm tests passed with `-race` on devbox.
- Full Linux `go test ./...` is blocked only by the native
  `storage/possum/lib` build requiring Cargo/libpossum, not by this branch.

Raw data:

- `swarm-netem-rtt50-20261130.jsonl`
- `swarm-netem-rtt50-loss1-20261130.jsonl`
- `swarm-netem-rated-rtt50-20261130.jsonl`
- `swarm-netem-rated-rtt50-stall5-retry-20261130.jsonl`
- `swarm-netem-rated-rtt50-loss1-20261130.jsonl`
- `swarm-netem-rated-rtt50-loss1-stall10-20261130.jsonl`
- `swarm-netem-rtt50-loss1-baseline-failures-20261130.log`
