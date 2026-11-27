# Swarm Transfer Optimization Plan

Status: pre-implementation design

Baseline: `master` at `5548cc3e`

Target branch: `perf/swarm-transfer`

## Target Scenario

Optimize a swarm with:

- one or very few full seeds;
- many downloaders;
- heterogeneous download/upload capacity and RTT;
- a short-lived distribution window where the first complete downloaders can
  become new seeds.

The primary objective is to reduce swarm completion time, especially p50/p90/p100,
without material bandwidth duplication or regressions for normal multi-seed swarms.

## Current Behavior

The current implementation is efficient but mostly connection-local:

- A seed remains unchoked for every interested peer. Upload selection is driven
  by each connection's request queue and the shared upload rate limiter rather
  than a seed-wide upload schedule.
- Non-seed upload is gated by a coarse per-connection uploaded/downloaded delta.
- Piece ordering already considers priority, partial state, availability, and
  piece index.
- Request slots adapt through successful demand, but there is no global seed
  choker, optimistic unchoke cycle, or classic endgame duplicate request.
- Super seeding is not implemented.

Relevant code:

- `peerconn.go`: `uploadAllowed`, `upload`, `nominalMaxRequests`
- `requesting.go`: request ordering, stealing, and slot updates
- `internal/request-strategy/order.go`: piece ordering
- `internal/peer-wire/state.go`: choke and request message state

## Design Principles

1. Preserve current behavior when every new feature is disabled.
2. Keep every optimization independently enableable and benchmarkable.
3. Prefer deterministic state machines with injected clock and randomness.
4. Avoid new long-held client locks or per-block global scans.
5. Make seed selection and piece distribution observable before tuning them.
6. Treat super seeding as an optional distribution-efficiency mode, not the
   default fast-swarm algorithm.

## Planned Components

### 1. Swarm observability

Add counters and snapshots needed to evaluate the optimizer:

- seed upload slot count and rotations;
- optimistic unchokes;
- bytes and blocks sent per selected peer;
- duplicate and cancelled block requests;
- endgame activations and wins;
- time from first chunk to useful swarm dissemination;
- request queue depth, timeouts, and reject rate.

Exit condition: a benchmark run can explain where seed bandwidth went and why a
peer was selected or choked.

### 2. Seed upload choker

Introduce a seed-wide upload scheduler with:

- fixed upload slots, initially 8;
- round-robin quota based on uploaded bytes and piece count;
- an anti-leech mode favoring new and nearly complete peers;
- an optional rate-based mode that adds slots while marginal throughput is
  useful;
- one rotating optimistic slot;
- hysteresis and minimum service time to avoid churn.

Initial default should be conservative. Pure `fastest_upload` is not the default
because it can improve one peer's completion time while worsening swarm-wide
completion time.

Exit condition: slot selection is deterministic under an injected clock and the
seed does not leave useful upload capacity idle.

### 3. Endgame block requests

When a torrent has few remaining blocks or no unowned candidate blocks:

- duplicate a missing block to at most one backup peer;
- cap duplicate fan-out;
- accept the first response;
- cancel the remaining copies;
- expire duplicates back to the normal request path.

Exit condition: tail latency improves without sustained duplicate traffic.

### 4. Adaptive request pipeline

Adjust per-peer request depth from observed throughput and round-trip time:

- maintain a small minimum queue;
- increase after useful data arrives;
- preserve the existing burst/backpressure limits;
- shrink the queue after timeouts or rejects.

Exit condition: fast peers keep their pipelines full while slow peers do not
accumulate excessive buffered requests.

### 5. Experimental super seeding

Implement super seeding only for a full seed and only when explicitly enabled:

- advertise one or two low-availability pieces per peer;
- reject requests outside the advertised set;
- rotate after the peer reports having the piece;
- leave super seeding automatically after enough replica seeds exist.

This mode optimizes uploaded-byte efficiency and piece diversity. It is not
expected to maximize every peer's immediate speed and must not become the
default without benchmark evidence.

### 6. Fair upload scheduling

If the preceding stages leave measurable unfairness:

- add per-peer minimum progress under a shared rate limit;
- prevent one connection from monopolizing the writer;
- preserve priority for active and rare-piece-serving peers.

This is lower priority than choker and endgame because it has a larger blast
radius.

## Required Implementation Order

Each phase must end with focused `go test`, a local commit, and a benchmark note.
Do not combine phases in one commit.

1. Baseline metrics and deterministic benchmark harness.
2. Seed upload choker, disabled by default.
3. Enable choker for seeds after benchmark and compatibility checks.
4. Endgame block requests, disabled by default.
5. Adaptive request pipeline.
6. Experimental super-seeding mode.
7. Fair upload scheduling only if measured unfairness remains.

The first implementation commit must be the benchmark harness. It establishes a
stable baseline before any transfer logic changes.

## Phase Acceptance

For every phase:

- `go test ./...` passes;
- focused `go test -race` passes for changed concurrency paths;
- feature-disabled behavior is unchanged;
- benchmark results are recorded against the baseline commit;
- no test depends on wall-clock sleeps or unordered goroutine scheduling when an
  injected state machine can test the same logic.

## Expected Local Commit Sequence

1. `docs(perf): define swarm transfer optimization plan`
2. `docs(perf): define swarm core test strategy`
3. `docs(perf): define before-after benchmark protocol`
4. `test(perf): add deterministic swarm benchmark harness`
5. `perf(seed): add configurable upload choker`
6. `perf(request): add endgame block requests`
7. `perf(request): adapt peer request pipeline`
8. `feat(seed): add experimental super seeding`
9. `perf(upload): add fair upload scheduling` only if required by results

Benchmark data and tuning-only threshold changes should use separate commits from
behavioral changes when possible.
