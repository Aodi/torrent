# Experimental Super Seeding Evaluation

Date: 2026-11-27

Branch: `perf/swarm-transfer`

## Scenario

- 1 complete seed and 4 leechers;
- 4 MiB payload;
- 256 KiB pieces;
- leecher fanout 2;
- seed upload limit 1 MiB/s;
- leecher upload limit 512 KiB/s;
- leecher download limit 2 MiB/s;
- 2 advertised pieces per peer;
- automatic exit after 1 replica seed;
- 60-second timeout.

## Results

Normal seeding baseline:

- t50 9.54 s;
- t90 10.94 s;
- t100 10.94 s;
- seed upload 12.50 MB.

Super seeding runs:

| Run | t50 | t90 | t100 | Seed upload |
| --- | ---: | ---: | ---: | ---: |
| 1 | 4.91 s | 6.38 s | 6.38 s | 7.72 MB |
| 2 | 4.86 s | 6.75 s | 6.75 s | 8.11 MB |
| 3 | 4.81 s | 6.20 s | 6.20 s | 7.54 MB |
| 4 | 4.72 s | 6.94 s | 6.94 s | 8.31 MB |

The median super-seeding t100 is about 6.57 seconds. Seed upload is approximately
36 percent lower than the normal seeding sample.

## Behavior Confirmed

- the full bitfield is withheld while super seeding is active;
- peers receive only configured piece suggestions;
- unassigned piece requests are rejected or ignored;
- new low-availability pieces rotate in after a peer reports the advertised piece;
- mode exits after the configured replica seed count;
- normal transfer resumes after exit.

## Decision

Keep super seeding opt-in. The result is promising for one-seed distribution, but
this is a small loopback sample and not enough to enable it for all production
swarms.

## Next Evaluation

Run at least five attempts for each of the 10, 50, and 100-leecher scenarios and
compare:

- normal seeding;
- super seeding with 2 pieces per peer;
- super seeding with exit after 1 and 3 replica seeds;
- super seeding combined with the selected choker and request pipeline.
