# Swarm Optimization Test Plan

This plan defines the tests required before and during the swarm transfer
optimization work. Tests should isolate decisions from scheduling whenever
possible and use end-to-end tests only for integration and performance.

## Test Layers

### 1. Deterministic unit tests

Use table-driven tests for pure decision logic. Inject the clock and random source
where selection order would otherwise be unstable.

Required coverage:

- upload slot count and slot ordering;
- round-robin quota completion and rotation;
- anti-leech score boundaries: new peer, middle peer, near-complete peer;
- optimistic slot rotation and exclusion from normal slots;
- endgame activation and deactivation thresholds;
- duplicate request fan-out cap;
- first-response wins and duplicate cancellation;
- request pipeline growth and shrink boundaries;
- super-seeding piece assignment, rejection, and rotation;
- disabled feature paths preserve existing behavior.

Tests should use small synthetic state and avoid real network I/O.

### 2. Focused integration tests

Use in-process clients and a local tracker or direct peer injection for:

- seed chokes and unchokes the selected peer set;
- a blocked upload queue is resumed after unchoke;
- endgame duplicates are cancelled after the winning block arrives;
- a fast peer increases its request pipeline while a timeout shrinks it;
- a super seed advertises a piece and rotates after the peer reports it has it.

Avoid fixed sleeps. Wait on explicit state notifications, callbacks, or bounded
polling with a diagnostic timeout.

### 3. Race and invariant tests

Run the following after every concurrency-related phase:

    go test -race ./...

At minimum, run race tests for the affected root and subpackages. Add assertions
for:

- no request remains owned by a closed peer;
- no duplicate block has more than the configured number of owners;
- choke changes cannot deadlock with the writer;
- no timer or goroutine outlives its torrent after cancellation.

### 4. Benchmark harness

The benchmark harness is the first implementation commit. It must support:

- one or more seeds;
- configurable leecher count;
- configurable upload/download limits; RTT is supplied by external network
  shaping when a scenario requires non-loopback latency;
- a synthetic profile and a Breeze production profile with production
  connection limits;
- fixed torrent fixture and piece length;
- feature flags for every optimization;
- deterministic completion timestamps;
- per-peer upload attribution and piece-coverage snapshots;
- JSON output for machine comparison.

The harness must fail with a nonzero status on missing peers, inconsistent byte
counts, or torrent completion timeouts.

## Scenario Matrix

Minimum matrix:

| Case | Seeds | Leechers | Seed Upload | Leecher Upload | RTT |
| --- | ---: | ---: | ---: | ---: | ---: |
| small | 1 | 10 | 100 Mbps | 50 Mbps | 20 ms |
| target | 1 | 50 | 100 Mbps | 20 Mbps | 50 ms |
| stressed | 1 | 100 | 100 Mbps | 20 Mbps | 80 ms |
| heterogeneous | 2 | 50 | mixed | mixed | 20-120 ms |
| churn | 1 | 50 | 100 Mbps | 20 Mbps | 50 ms |

Optional cases:

- equal-capacity peers;
- one very slow leecher;
- piece sizes from 256 KiB to 4 MiB;
- delayed join for 10 to 50 percent of leechers.

## Core Logic Tests Per Stage

### Seed choker

- eight peers with fewer than eight slots: all selected;
- more peers than slots: exact slot count selected;
- an optimistic slot can bootstrap a connected peer before it becomes interested;
- completed quota loses preference after the minimum service time;
- peer with recent useful progress wins tie-breaks;
- rotating optimistic peer is selected exactly once per cycle;
- disabled choker follows the current unchoke path.

### Endgame

- no duplicate below the activation threshold;
- one backup request at the threshold;
- maximum fan-out is enforced;
- removing the primary holder promotes a duplicate holder;
- removing a duplicate leaves the primary unchanged;
- first completion cancels other owners;
- timeout removes the stalled owner and allows a new backup;
- non-endgame behavior is unchanged.

### Adaptive pipeline

- initial minimum queue;
- growth after useful chunks;
- no growth on reject or timeout;
- shrink after consecutive stalls;
- configured maximum is never exceeded;
- request stealing still respects ownership and grace period.

### Super seeding

- only allowed on a complete seed;
- each peer has one or two advertised pieces;
- pieces are selected by lowest availability without duplicate assignment when possible;
- unavailable requests are rejected;
- piece rotates after the peer reports it has the advertised piece;
- mode exits when configured replica-seed target is reached;
- disabled mode sends the normal bitfield.

## Commands

Focused test runs:

    go test ./...
    go test -race ./...
    go test -run TestSeedChoker ./...
    go test -run TestEndgame ./...
    go test -run TestRequestPipeline ./...
    go test -run TestSuperSeed ./...

Benchmark runs and environment overrides are documented in the before-after
protocol document.

## Commit Gates

Every behavioral commit must satisfy:

- focused tests pass;
- full `go test ./...` passes;
- relevant `-race` tests pass;
- feature-off tests pass unchanged;
- no new dependency is introduced solely for tests;
- test code is table-driven and concise, with fixtures shared across cases.

If a test cannot be deterministic, prefer a unit-testable state extraction over a
long integration test with sleeps.
