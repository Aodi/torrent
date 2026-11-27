# Bounded Endgame Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Implementation: `70109d74`

## Scenario

- 1 seed and 4 leechers;
- 4 MiB payload;
- 256 KiB pieces;
- full leecher mesh through forward fanout 3;
- seed upload limit 1 MiB/s;
- leecher upload limit 512 KiB/s;
- leecher download limit 2 MiB/s;
- endgame threshold 4 MiB;
- maximum 2 holders per block;
- duplicate grace 0 ms;
- 45-second timeout.

## Results

Two of three runs completed.

| Run | t50 | t90 | t100 | Duplicate requests | Seed utilization |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 9.75 s | 10.03 s | 10.03 s | 172 | 1.096 |
| 2 | 10.81 s | 11.25 s | 11.25 s | 134 | 1.088 |
| 3 | timed out | timed out | timed out | unavailable | unavailable |

The third run stalled at 1,654,784 of 4,194,304 bytes.

## Interpretation

The successful runs prove that:

- duplicate requests are generated;
- multiple holders coexist for the same block;
- first response wins without corrupting request state;
- duplicate payload remains bounded by the configured fanout.

The failed run means bounded endgame alone is not sufficient to make the
sustained swarm deterministic. The remaining stall can occur before the final
few blocks while a peer still has significant data left, so request pipeline
starvation or unchoke behavior is still a plausible contributor.

## Decision

Keep endgame disabled by default.

Do not raise the duplicate fanout or duplicate large portions of the torrent
based on this sample. The observed duplicate counts are already high relative to
the 4 MiB payload, and more duplication would increase traffic without a proven
completion-time benefit.

## Next Evaluation

Proceed with the adaptive request pipeline stage, then rerun this exact scenario.
The next comparison should include:

- baseline without endgame;
- endgame only;
- adaptive pipeline only;
- adaptive pipeline plus endgame;
- success rate across at least five attempts.
