# Architecture

```
raft        the consensus algorithm, as a state machine with no clock, network or goroutines
kv          a key-value store replicated by raft; Server runs it in real time, Client talks to it
transport   raft messages as JSON over HTTP, for real processes
sim         the same kv and raft code on a simulated network and clock, with fault injection
lincheck    decides whether a history of client operations is linearizable
dashboard   the simulator in slow motion, a stream of its state, and the browser UI
cmd/raft98  the command line
```

`raft` and `kv` do not know whether they are running in the simulator or in
a real process. That is the decision everything else follows from.

## Decisions

### The core is a deterministic state machine

`raft.Raft` is driven from outside. The caller says "one tick has passed"
(`Tick`) or "this message arrived" (`Step`), and collects what Raft wants done
(`Ready`): messages to send, entries to apply, a snapshot to load, reads that may
be answered.

*What lost:* a goroutine per peer with timers and a mutex, the shape most
teaching implementations have. It reads naturally but a failure depends on
the scheduler, so it can rarely be reproduced. With the state machine, a
simulated run is a pure function of its seed, and a failing seed fails
every time.

### Durable writes are synchronous

Term, vote and entries are on disk before the message that promises them
leaves. There is no asynchronous storage pipeline.

*What lost:* etcd's design, where the driver persists in parallel with
sending. It has higher throughput, but the ordering rules become the caller's
problem. Here they cannot be got wrong.

### One log file and one snapshot file

`FileStorage` appends records with a length and a checksum, and syncs each one.
A snapshot is written beside the old one and renamed into place, and then the
log is rewritten the same way.

A crash can fall between those two renames. Opening the storage detects that
and finishes the rewrite. An earlier version reconciled the two only in
memory, which lost entries after a second restart. The test is
`TestFileStorageAppendAfterInterruptedSnapshot`. A bad checksum on the last
record is a torn write and is dropped. Anywhere else it is disk corruption, and
the node refuses to start, because it may have promised those entries to a
leader. One case stays ambiguous: damage to a record's length that makes it
run past the end of the file looks the same as a torn write.

### Reads use ReadIndex

A `get` does not go through the log. The leader notes its commit index,
confirms with a round of heartbeats that a majority still follows it, waits
until it has applied that index, and answers.

*What lost:* leader leases, which skip the round trip but depend on clocks
that drift by a bounded amount. The simulator runs clocks up to nine times
apart, and no lease survives that.

### Exactly-once writes

Each client has an ID and numbers its writes. The state machine remembers the
last number and answer per client, and snapshots include that table. A
retried write returns the first answer instead of running again.

This holds for a client with one write in flight at a time. The dashboard's
client keeps a small pool of identities for that reason.

### A leader that cannot reach a majority steps down

The paper lets it carry on, harmlessly. Stepping down after one election
timeout without answers tells its clients to look elsewhere, and stops its log
from growing with entries that will be thrown away.

Not included: PreVote. A node returning from a partition has a higher term and
forces an election, even though nothing was wrong. You can watch it happen in
"Cut the leader off".

## How it is tested

- **Unit tests** pin single rules from the paper, such as "never commit an entry
  from an earlier term by counting copies" (section 5.4.2).
- **Fault injection** (`sim.Run`) runs 3 or 5 nodes through crashes, restarts,
  partitions, pauses, lost, duplicated and reordered messages, crashes just
  after sending a vote or an acknowledgement, and clocks of different speeds.
  After every event a checker looks for violations of the properties in the
  paper's Figure 3. Then everything is repaired, and every client operation
  has to finish and all replicas have to match.
- **Linearizability.** The clients' history of each run has to be explainable
  by some order of operations on a single store. `lincheck` searches for one.
  It is itself tested against brute force on random histories.
- **Mutation testing** (`scripts/mutants.sh`) puts 11 known mistakes into the
  code, one at a time, and checks that the tests fail.

Mutation testing changed the simulator. At first fault injection alone missed
three of the mistakes, among them a leader that answers reads without checking
that it still leads. An old leader always stepped down at about the time a new
one could exist, so there was no moment to read stale data. Clocks of
different speeds, overlapping elections and more patient clients opened those
moments up.

The simulator keeps disks in memory, so it does not exercise the file format.
`TestFileStorageMatchesModelAcrossCrashes` covers that separately, with random
writes and crashes checked against the in-memory storage.

## The dashboard

`dashboard.Demo` owns a `sim.Cluster`. One goroutine moves simulated time
forward, carries out commands, and every 50 ms describes what changed in a
`Frame`.

- **Nothing waits for a browser.** Each one has a queue of 16 encoded frames.
  If it is full, the browser misses frames and later gets one complete frame
  instead. A frame is encoded once, however many are watching.
- **Nothing grows.** The event log, client operations and messages per frame
  have limits, logs are compacted every 20 entries, and the safety checker,
  which remembers everything, is off in the demo.
- **Commands are numbered.** The answer to a command carries a number, and
  every frame says which number it includes. The guide uses this to avoid
  judging a step by a frame from before it.

*What lost:* WebSockets, because traffic is one way and Server-Sent Events
reconnect by themselves. Running the simulator in the browser through
WebAssembly, because two tabs could not watch the same cluster and the
download would be several megabytes. A front-end framework and build step,
because the page is about 100 KB of plain modules embedded in the binary.

## Limits

- Membership is fixed. There are no configuration changes.
- Snapshots travel in one message. Very large ones would need chunks.
- Each proposal is written and synced alone, so throughput is bounded by the
  disk's sync time. Batching would be the first thing to add.
- Nodes do not authenticate each other. Run them on a network you trust.
