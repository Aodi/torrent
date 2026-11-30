# Swarm Before/After Benchmark Protocol

This protocol compares the current `master` behavior with each optimization stage.
The baseline commit is `5548cc3e`. Results are only comparable when the same
fixture, limits, peer count, scheduler settings, and hardware are used.

## Baseline Rules

1. Run the optimization-disabled build first.
2. Use the same torrent fixture and piece length for every run.
3. Disable DHT, PEX, web seeds, and external trackers unless they are the subject
   of a case.
4. Pin the benchmark to one tracker topology and seed set.
5. Record the commit hash, Go version, OS, CPU, and network limits.
6. Run each case at least three times and use the median for decisions.
7. Keep raw JSON results and a short summary in the benchmark result directory.

## Comparison Sets

| Set | Configuration |
| --- | --- |
| B0 | Baseline, all optimizations disabled |
| B1 | Seed choker |
| B2 | Seed choker + optimistic unchoke |
| B3 | B2 + endgame |
| B4 | B3 + adaptive request pipeline |
| B5 | B4 + super seeding experiment |
| B6 | B4 + optional fair upload scheduler |

Every set uses the same scenario matrix from the test plan.

## Harness Invocation

The first harness lives in the root package as a Go benchmark:

    go test -run=TestDoesNotExist -bench=BenchmarkSwarmTransfer -benchtime=1x .

Configuration is supplied through environment variables:

| Variable | Meaning |
| --- | --- |
| `TORRENT_SWARM_PROFILE` | `synthetic` or `breeze-production` |
| `TORRENT_SWARM_SCENARIO` | Result label |
| `TORRENT_SWARM_SEEDS` | Full seed count |
| `TORRENT_SWARM_LEECHERS` | Leecher count |
| `TORRENT_SWARM_PIECE_LENGTH` | Piece length in bytes |
| `TORRENT_SWARM_PIECES` | Piece count |
| `TORRENT_SWARM_PEER_FANOUT` | Forward leecher-to-leecher links |
| `TORRENT_SWARM_ESTABLISHED_CONNS` | Per-torrent established connection limit |
| `TORRENT_SWARM_HALF_OPEN_CONNS` | Per-torrent half-open limit |
| `TORRENT_SWARM_TOTAL_HALF_OPEN_CONNS` | Client-wide half-open limit |
| `TORRENT_SWARM_DROP_COMPLETED_PEERS` | Drop connections after both sides complete |
| `TORRENT_SWARM_SEED_CHOKER` | Enable the seed upload choker |
| `TORRENT_SWARM_SEED_CHOKER_MODE` | `round-robin`, `anti-leech`, or `fastest-upload` |
| `TORRENT_SWARM_SEED_CHOKER_SLOTS` | Total seed upload slots |
| `TORRENT_SWARM_SEED_CHOKER_OPTIMISTIC_SLOTS` | Rotating optimistic slots |
| `TORRENT_SWARM_SEED_CHOKER_ROUND_SECONDS` | Choker round interval |
| `TORRENT_SWARM_SEED_CHOKER_MIN_SERVICE_SECONDS` | Minimum uninterrupted service time |
| `TORRENT_SWARM_SEED_CHOKER_PIECE_QUOTA` | Pieces allowed before quota rotation |
| `TORRENT_SWARM_UPLOAD_CHOKER` | Enable upload-slot choker for both seeds and leechers |
| `TORRENT_SWARM_UPLOAD_CHOKER_MODE` | Upload choker mode |
| `TORRENT_SWARM_UPLOAD_CHOKER_SLOTS` | Upload slots for all torrents |
| `TORRENT_SWARM_UPLOAD_CHOKER_OPTIMISTIC_SLOTS` | Rotating optimistic upload slots |
| `TORRENT_SWARM_UPLOAD_CHOKER_ROUND_SECONDS` | Upload choker round interval |
| `TORRENT_SWARM_UPLOAD_CHOKER_MIN_SERVICE_SECONDS` | Minimum upload service time |
| `TORRENT_SWARM_UPLOAD_CHOKER_PIECE_QUOTA` | Uploaded pieces before rotation |
| `TORRENT_SWARM_ENDGAME` | Enable bounded endgame duplicate requests |
| `TORRENT_SWARM_ENDGAME_THRESHOLD_BYTES` | Remaining-byte threshold for endgame |
| `TORRENT_SWARM_ENDGAME_MAX_PEERS` | Maximum holders per block |
| `TORRENT_SWARM_ENDGAME_GRACE_MILLISECONDS` | Minimum holder age before duplication |
| `TORRENT_SWARM_REQUEST_PIPELINE` | Enable the rate-based request window |
| `TORRENT_SWARM_REQUEST_PIPELINE_MIN` | Minimum outstanding requests |
| `TORRENT_SWARM_REQUEST_PIPELINE_MAX` | Maximum adaptive request window |
| `TORRENT_SWARM_REQUEST_PIPELINE_QUEUE_MILLISECONDS` | Target queue time |
| `TORRENT_SWARM_REQUEST_STALL_TIMEOUT_MILLISECONDS` | Release a peer's requests after this much download inactivity; zero disables |
| `TORRENT_SWARM_SUPER_SEEDING` | Enable experimental super seeding |
| `TORRENT_SWARM_SUPER_SEEDING_PIECES_PER_PEER` | Pieces advertised per peer |
| `TORRENT_SWARM_SUPER_SEEDING_EXIT_REPLICAS` | Replica seed count that exits the mode |
| `TORRENT_SWARM_SEED_UPLOAD_BPS` | Seed upload limit in bytes/second |
| `TORRENT_SWARM_LEECHER_UPLOAD_BPS` | Leecher upload limit in bytes/second |
| `TORRENT_SWARM_LEECHER_DOWNLOAD_BPS` | Leecher download limit in bytes/second |
| `TORRENT_SWARM_RTT_MILLISECONDS` | User-space per-connection RTT approximation, with half applied to each Read and Write |
| `TORRENT_SWARM_TIMEOUT_SECONDS` | Per-run completion timeout |
| `TORRENT_SWARM_RESULT_FILE` | Optional JSON result path |
| `TORRENT_SWARM_GIT_REVISION` | Optional revision override for result metadata |

The harness uses loopback TCP. Apply RTT or packet-loss shaping outside the test
process so the result includes the intended network conditions.

On Linux, `scripts/linux-swarm-netem.sh` applies one-way delay and loss to a
network interface and cleans it up on exit. For example:

    TORRENT_NETEM_DELAY_MS=25 TORRENT_NETEM_LOSS_PERCENT=0 \
      bash scripts/linux-swarm-netem.sh ./torrent-swarm.test \
      -test.run '^$' -test.bench '^BenchmarkSwarmTransfer$'

Use one-way delay. On loopback, a 25 ms netem delay produces approximately a
50 ms RTT.

The synthetic profile is a quick correctness check. The `breeze-production`
profile uses a 30-connection torrent limit, eight half-open connections, a 4 MiB
piece size, and 50 leechers. Result JSON includes build/platform metadata,
per-peer seed upload attribution, and piece coverage samples.

## Primary Metrics

### Completion

- t50: time until 50 percent of leechers complete;
- t90: time until 90 percent complete;
- t100: time until all complete;
- completion time p50, p90, and maximum across peers.

### Distribution efficiency

- time until the first replica seed exists;
- time until 4, 8, and 16 partial seeds exist;
- number of peers with at least one rare piece after fixed intervals;
- unique piece coverage across the swarm.

### Seed utilization

    seed utilization =
      seed payload bytes uploaded
      / (seed upload limit * elapsed time)

Report utilization per seed and aggregate.

### Request efficiency

- useful payload bytes / total payload bytes uploaded;
- duplicate block bytes / total payload bytes;
- cancelled bytes / total payload bytes;
- request timeout rate;
- reject rate;
- average and p95 outstanding requests per peer.

### Fairness

- Gini coefficient of leecher completion time (0 is equal completion time);
- p90 completion time / best completion time;
- seed upload byte share of the top 10 percent of peers (sorted by bytes uploaded).

## Decision Gates

The exact improvement target should be fixed after collecting B0, but the first
comparison must apply these gates:

- no feature may regress t90 by more than 2 percent without a documented reason;
- seed utilization must not fall more than 2 percentage points below B0;
- duplicate payload must remain below 5 percent unless endgame is active;
- any claimed optimization must improve t90 by at least 10 percent, or reduce
  duplicate payload by at least 25 percent without worsening t90;
- fairness improvements are only accepted if t90 does not regress;
- super seeding must not be enabled by default unless it wins the target matrix
  and has an acceptable worst-case fallback.

## Stage Comparison

### Seed choker

Compare B0 and B1 directly. Expected result: better seed utilization and lower
p90 completion time, with no material increase in request rejects.

### Optimistic unchoke

Compare B1 and B2. Expected result: faster discovery of useful peers and fewer
starved new connections.

### Endgame

Compare B2 and B3. Expected result: lower tail time and fewer stalled final
blocks; duplicate payload must remain bounded.

### Adaptive pipeline

Compare B3 and B4. Expected result: higher throughput on fast links and fewer
idle request slots on high-RTT links.

### Super seeding

Compare B4 and B5 only on the single-seed cases. It should reduce duplicate seed
uploads and improve early piece diversity. If it slows the target all-complete
time, keep it opt-in and report the tradeoff.

### Fair scheduling

Compare B4 and B6. Accept only if fairness improves and aggregate completion time
does not regress.

## Output Format

Each run writes JSON with:

~~~json
{
  "scenario": "target",
  "profile": "breeze-production",
  "git_revision": "...",
  "t90_seconds": 0.0,
  "completion_gini": 0.0,
  "seed_upload_bytes": 0,
  "seed_upload_top_10pct_share": 0.0,
  "swarm_upload_ratio": 0.0,
  "peers": [],
  "coverage": []
}
~~~

The summary committed with each optimization must include:

- baseline and candidate commit hashes;
- machine and network setup;
- scenario;
- t50/t90/t100;
- seed utilization;
- duplicate and timeout rates;
- fairness metrics;
- pass/fail decision against the gates.

## Required Follow-Up

The benchmark harness and production profile have landed. The next implementation
milestone is the feature-disabled seed choker state machine. Benchmark results
remain provisional until the production profile has been run repeatedly with
external network shaping.
