# Seed Choker A/B Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Implementation baseline: `d26024d6`

## Decision

Keep `ClientConfig.SeedChoker.Enabled` disabled by default.

The integrated choker is functionally correct in focused and two-peer smoke
tests, but the current no-endgame request path makes sustained A/B runs unstable.
Selecting a default mode from these samples would mix choker behavior with an
existing tail-stall failure.

## Initial Sustained Scenario

Configuration:

- 1 seed and 10 leechers;
- 8 MiB payload;
- 256 KiB pieces;
- seed upload limit 2 MiB/s;
- leecher upload limit 1 MiB/s;
- leecher download limit 4 MiB/s;
- choker disabled baseline.

Result: a leecher stalled at 2,490,368 of 8,388,608 bytes and the run timed out
after 60 seconds. The run was discarded because it did not produce a comparable
completion distribution.

## Reduced Sustained Scenario

Configuration:

- 1 seed and 4 leechers;
- 8 MiB payload;
- 256 KiB pieces;
- seed upload limit 1 MiB/s;
- leecher upload limit 512 KiB/s;
- leecher download limit 2 MiB/s;
- two leecher-to-leecher links per peer;
- choker disabled baseline.

Valid completed runs:

| Run | t50 | t90 | t100 | Seed upload | Swarm ratio |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 18.10 s | 18.67 s | 18.67 s | 20.61 MB | 1.0015 |
| 2 | 19.74 s | 21.00 s | 21.00 s | 23.05 MB | 1.0020 |

The third run stalled at 1,425,408 of 8,388,608 bytes and timed out after 60
seconds.

## Choker Smoke

Enabled round-robin smoke configuration:

- 1 seed and 4 leechers;
- 2 MiB payload;
- 30-second timeout;
- 1-second round interval.

The run completed with t100 around 1.02 seconds and correct peer attribution. This
confirms integration, timer-driven rounds, optimistic bootstrap, and update-path
choking work together. It is not a performance comparison against the sustained
baseline because payload size and duration differ.

## Observations

1. The choker runtime activates and completes transfers when enabled.
2. Optimistic bootstrap is required for this client stack because some peers do
   not become Interested until the seed's first unchoke.
3. Timer-driven rounds are required because a selected peer can finish before any
   other writer wakes.
4. The current no-endgame tail path can stall both disabled and sustained
   rate-limited swarms, so mode ranking is not statistically meaningful yet.

## Required Follow-Up

Before choosing a default mode or enabling the choker:

1. Bounded endgame is implemented on this branch; verify it on the sustained
   matrices.
2. Re-run the sustained 3, 4, and 10-leecher matrices.
3. Run at least five attempts per configuration and report both success rate and
   completed-run medians.
4. Compare optimistic slots 0 and 1 independently.
5. Keep the choker disabled until one mode improves t90 without reducing seed
   utilization or increasing duplicate payload materially.
