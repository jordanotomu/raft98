# How it is tested

Everything here can be repeated with the command shown. The results are from an
Apple M4 Pro.

| Command | What it does | Takes |
|---|---|---|
| `make test` | unit tests and 64 random runs | seconds |
| `make race` | the same, with Go's race detector | under a minute |
| `make sweep` | 2,000 random runs | seconds |
| `make mutants` | breaks the code on purpose and checks the tests notice | 2 minutes |
| `make soak` | the demo at full speed, watching memory | 10 minutes |
| `make e2e` | the page in Chrome, with an accessibility check | 2 minutes |

`make e2e` needs Chrome, and `npm install` in `e2e` the first time.

## Random runs

Each run starts 3 or 5 simulated nodes and several clients, then crashes nodes,
splits the network, loses, repeats and reorders messages, freezes processes and
runs clocks at different speeds.

After every event a checker looks for anything the Raft paper says must never
happen (its Figure 3): two leaders in one term, a leader rewriting its own log,
logs that disagree, a committed entry missing from a new leader, two nodes applying
different entries. Then everything is repaired. Every client request has to
finish, all nodes have to hold the same data, and what the clients saw has to
be [linearizable](https://en.wikipedia.org/wiki/Linearizability): explainable
as if there were only one copy.

```
$ make sweep
    scenario_test.go:89: 2000 seeds in 6.345s: 20390 simulated seconds, 631799 client ops, 10592382 messages (2274562 dropped), 34629 crashes, 14089 partitions, 24507 elections, 17017675 node-state safety checks, 1814511 applies checked, 0 histories inconclusive
--- PASS: TestRandomizedFaults (6.34s)
    --- PASS: TestRandomizedFaults/seeds (0.02s)
PASS
ok  	github.com/jordanotomu/raft98/sim	6.516s
```

The same test takes any number of seeds. 100,000 took two minutes on an M-series
laptop and found nothing:

```
$ go test ./sim -run TestRandomizedFaults -seeds 100000 -timeout 60m
    scenario_test.go:89: 100000 seeds in 1m59.262s: 1020081 simulated seconds, 31268570 client ops, 523925049 messages (112819988 dropped), 1713634 crashes, 716734 partitions, 1215699 elections, 846539905 node-state safety checks, 89856133 applies checked, 0 histories inconclusive
--- PASS: TestRandomizedFaults (119.26s)
```

A run depends only on its seed. If one fails, it prints the command to replay it:

```
go test ./sim -run TestRandomizedFaults -seed 42 -v
```

## Bugs put in on purpose

Tests that pass prove little unless they fail on broken code. This script makes 11
mistakes, one at a time, that are easy to make when writing Raft. The second
column is the unit tests alone, the third the random runs alone.

```
$ make mutants
MUTANT                                 UNIT     RANDOMIZED RANDOMIZED FAILURE
commit-old-term-by-counting            CAUGHT   CAUGHT     panic: raft: node 3 asked to overwrite committed entry 18
vote-ignores-log-freshness             CAUGHT   CAUGHT     panic: raft: node 1 asked to overwrite committed entry 1
vote-not-persisted                     CAUGHT   CAUGHT     safety violation: ELECTION SAFETY: nodes 2 and 3 are both leader in term 46
stale-term-messages-accepted           CAUGHT   CAUGHT     panic: raft: node 5 asked to overwrite committed entry 110
follower-commit-past-verified-prefix   CAUGHT   CAUGHT     panic: raft: node 2 asked to overwrite committed entry 3
no-conflict-truncation                 CAUGHT   CAUGHT     panic: raft: slice [28, 32) out of range (24, 30]
read-without-leadership-check          CAUGHT   CAUGHT     client history is not linearizable; smallest failing key history:
quorum-is-half                         CAUGHT   CAUGHT     panic: raft: node 2 asked to overwrite committed entry 17
interrupted-snapshot-leaves-stale-wal  CAUGHT   missed
no-exactly-once-dedup                  CAUGHT   CAUGHT     client history is not linearizable; smallest failing key history:
snapshot-drops-sessions                CAUGHT   CAUGHT     replicas diverged: node 1 and node 4 hold different data at index 96

caught by the full suite: 11/11; by randomized testing alone (2000 seeds): 10/11
```

The one the random runs miss is in the log file format. The simulator keeps its
disks in memory, so a separate test covers it
(`TestFileStorageMatchesModelAcrossCrashes`).

The number of runs matters. With 500, random testing alone catches only 6 of the
11, because some mistakes need rare timing: a voter that crashes while two
candidates ask, or an old leader that still answers after a new one has written.

Skewed clocks, overlapping elections and more patient clients were added to make
those moments more common. Over 5,000 runs they raised stale reads found from 8
to 15 and lost votes from 8 to 11, and 2,000 runs now catch one more mistake than
before. That is better, not solved, which is why each one also has a unit test.

## Memory

The demo at ten times real time, with two event streams attached and a crash every
five seconds. Memory has to level off and the simulation has to keep pace.

```
$ make soak
MINUTE     RSS_MB  SIMULATED_SECONDS         PACE
     0       18.2                 20        10.2x
     1       18.0                611        10.0x
     2       18.7               1211        10.0x
     3       18.2               1811        10.0x
     4       18.9               2410        10.0x
     5       17.5               3011        10.0x
     6       18.2               3611        10.0x
     7       18.7               4211        10.0x
     8       18.6               4811        10.0x
     9       18.3               5410        10.0x
    10       18.3               6012        10.0x
peak RSS 19.5 MB
```

## Drawing

Two Chrome windows watching the same demo, at 1440 by 900 on a 2x screen. Start
the demo first.

```
$ node e2e/fps.mjs
SPEED     TAB   FPS   95TH PERCENTILE FRAME   MOST MESSAGES AT ONCE
1/40      1    60.0                 16.8 ms                       9
1/40      2    60.0                 16.8 ms                       9
1/4       1    60.0                 16.8 ms                       9
1/4       2    60.0                 16.7 ms                       9
1         1    60.0                 16.7 ms                       9
1         2    60.0                 16.7 ms                       9
10        1    60.0                 16.7 ms                       9
10        2    60.0                 16.8 ms                       8
```
