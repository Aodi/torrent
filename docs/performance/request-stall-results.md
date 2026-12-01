# Request Stall Recovery Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

Implementation: `b3189147`

## Libtorrent Comparison

Libtorrent detects an outstanding piece that has made no progress for
`piece_timeout` seconds (20 seconds by default) and calls `snub_peer`. That clears
the peer's queued work and lets another peer request the blocks.

The Go request path previously released ownership only on choke, reject, cancel,
or connection close. A peer that stayed connected without answering could keep
the last useful blocks indefinitely. This explains the scattered 1.6 to 4.0 MiB
stalls seen before the final block.

## Implementation

`ClientConfig.RequestStallTimeout` now enables a per-peer watchdog. Zero keeps
the historical behavior and remains the default. When enabled, a peer with
outstanding requests and no useful download progress for the configured duration
cancels those requests and wakes every peer whose request queue is low.

The existing low-request writer timer was also corrected. It had treated an
empty request queue as a reason not to update requests and did not rearm itself
when the update was too early. With the watchdog enabled, it now periodically
rechecks low peers, covering the case where no peer has an outstanding request
to time out.

## Results

Scenario:

- 1 seed and 4 leechers;
- 4 MiB payload and 256 KiB pieces;
- full leecher mesh through fanout 3;
- seed upload limit 1 MiB/s;
- leecher upload limit 512 KiB/s and download limit 2 MiB/s;
- five independent attempts per configuration.

| Configuration | Success | t50 | t90 | t100 | Seed upload | Stall recoveries |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| baseline, no watchdog | 2/5 | 9.40 s | 10.01 s | 10.01 s | 10.99 MB | 0 |
| 10-second watchdog | 5/5 | 8.57 s | 16.12 s | 16.12 s | 11.11 MB | 1 |
| 5-second watchdog | 5/5 | 8.15 s | 10.20 s | 10.20 s | 11.19 MB | 1 |
| pipeline + 5-second watchdog | 5/5 | 6.49 s | 8.45 s | 8.45 s | 9.11 MB | 0 |
| endgame + 5-second watchdog | 5/5 | 8.87 s | 10.07 s | 10.07 s | 11.06 MB | 0 |
| pipeline + endgame + 5-second watchdog | 5/5 | 7.01 s | 8.50 s | 8.50 s | 9.17 MB | 0 |
| choker + pipeline + endgame + watchdog | 5/5 | 7.89 s | 9.46 s | 9.46 s | 10.45 MB | 1 |

All medians are over successful runs. Raw JSON is in
`swarm-stall-evaluation-20261127.jsonl`.

The first endgame + watchdog build completed 3/5 before the low-request writer
timer was fixed. The same configuration completed 5/5 after that fix. This
confirms that request cancellation alone did not cover peers that reached zero
outstanding requests without another wire event.

## Decision

Keep `RequestStallTimeout` disabled by default. The 5-second value is the best
candidate from this matrix: it removes the observed deterministic stalls and has
a much lower tail than 10 seconds without reducing success rate.

The result is still from a small loopback swarm. Before enabling the watchdog for
Breeze, run the 50-leecher production profile with external latency and packet
loss, then compare 3, 5, and 10-second values. Monitor stall recovery counts and
duplicate traffic to ensure normal slow peers are not being requeued.

## Per-Request Deadline Revision

Date: 2026-12-01

The watchdog now evaluates each request holder independently instead of resetting
one connection-wide progress timestamp when any chunk arrives. A timed-out block
is cancelled without cancelling healthy requests on the same connection. The peer
then enters a `snubbed` state with an outbound request window of one, and the
first useful chunk clears that state and restores the normal window.

Requests made while a peer is choking us remain preserved. The deadline resumes
when the peer unchokes and rearms from the per-request issue times.

Focused tests cover:

- one stale and one fresh request on the same peer;
- legacy single-holder request state;
- choke preservation and unchoke expiry;
- timer cancellation of only the stale request;
- snub-to-one window and useful-data restoration;
- peer interest recovery from HaveNone to HaveAll.

A Windows loopback `128 MiB x 50` smoke matrix used five-execution benchmark
runs with the watchdog enabled and disabled. No request timeout fired in these
healthy runs, so the matrix does not support a completion-time claim. The change
targets stalled blocks and heterogeneous peers; the next performance run must
include latency, loss, or deliberately slow peers that actually exercise the
deadline path.
