package sim

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/jordanotomu/raft98/lincheck"
)

// Scenario is one randomized fault-injection run. Everything not set is
// derived from Seed, so a seed alone identifies the run.
type Scenario struct {
	Seed     uint64
	Nodes    int   // 0: 3 or 5, chosen by seed
	ChaosMs  int64 // length of the fault-injection phase; default 8000
	Clients  int   // 0: 3 to 6, chosen by seed
	LinCheck bool  // run the linearizability checker on the history
}

// Report is the outcome of a Scenario.
type Report struct {
	Seed       uint64
	Nodes      int
	OK         bool
	Failure    string   // first problem found, empty if OK
	Violations []string // safety checker output
	Lin        lincheck.Verdict
	Ops        int // completed client operations
	Attempts   int // client requests including retries
	Stats      Stats
	Checks     CheckCounts
	SimMs      int64
	Wall       time.Duration
	Trace      []string // recent notable events, for debugging a failure
	Params     string   // human-readable derived parameters
}

// Run executes a scenario: a chaos phase with random crashes, restarts,
// partitions, message loss, duplication and delay while clients issue
// operations; then a recovery phase that heals everything and requires the
// cluster to finish every client operation and converge. Safety is checked
// at every step, and the client history is checked for linearizability.
func Run(sc Scenario) (rep Report) {
	start := time.Now()
	rep.Seed = sc.Seed
	pr := rand.New(rand.NewPCG(sc.Seed, 0xfa017))
	if sc.Nodes == 0 {
		sc.Nodes = []int{3, 5}[pr.IntN(2)]
	}
	if sc.ChaosMs == 0 {
		sc.ChaosMs = 8000
	}
	if sc.Clients == 0 {
		sc.Clients = 3 + pr.IntN(4)
	}
	cfg := Config{
		Seed:          sc.Seed,
		Nodes:         sc.Nodes,
		TickMs:        10,
		ElectionTick:  10,
		HeartbeatTick: 2,
		MinDelayMs:    1,
		MaxDelayMs:    5 + pr.Int64N(20),
		// Small batches split replication across many messages, which opens
		// the windows that Figure 8-style bugs need.
		MaxEntries:     []int{1, 2, 3, 8, 64}[pr.IntN(5)],
		DupRate:        pr.Float64() * 0.05,
		SnapshotEvery:  8 + pr.Uint64N(40),
		MaxEvents:      5_000_000,
		CrashAfterSend: []float64{0, 0.0005, 0.002}[pr.IntN(3)],
		ClockSkew:      []float64{0, 0.5, 2}[pr.IntN(3)],
	}
	if pr.IntN(3) == 0 {
		// Timeouts this short overlap all the time: several candidates per
		// term, split votes, and voters that crash while two of them ask.
		cfg.ElectionTick, cfg.HeartbeatTick = 4, 1
	}
	timeout := []int64{50, 100, 400}[pr.IntN(3)]
	maxDrop := pr.Float64() * 0.3
	rep.Nodes = sc.Nodes
	rep.Params = fmt.Sprintf("nodes=%d clients=%d delay=1-%dms dup=%.3f maxdrop=%.2f batch=%d snapshotEvery=%d crashpoints=%.4f skew=%.1f electionTick=%d clientTimeout=%dms",
		sc.Nodes, sc.Clients, cfg.MaxDelayMs, cfg.DupRate, maxDrop, cfg.MaxEntries, cfg.SnapshotEvery, cfg.CrashAfterSend, cfg.ClockSkew, cfg.ElectionTick, timeout)

	var trace []string
	cfg.Hooks.OnEvent = func(e Event) {
		trace = append(trace, fmt.Sprintf("%7dms  %s", e.At, e.Text))
		if len(trace) > 400 {
			trace = trace[len(trace)-200:]
		}
	}
	defer func() {
		if p := recover(); p != nil {
			rep.OK = false
			rep.Failure = fmt.Sprintf("panic: %v\n%s", p, debug.Stack())
		}
		rep.Trace = trace
		rep.Wall = time.Since(start)
	}()

	c := New(cfg)
	w := NewWorkload(c, WorkloadConfig{Clients: sc.Clients, TimeoutMs: timeout})
	w.Start()

	// Chaos phase.
	chaos := &chaosMonkey{c: c, maxDrop: maxDrop, defaultMaxDelay: cfg.MaxDelayMs}
	chaos.schedule()
	c.RunFor(sc.ChaosMs)
	chaos.stopped = true
	c.cfg.CrashAfterSend = 0

	// Recovery phase: repair everything and demand progress. Raft promises
	// safety under any timing, but progress only while messages travel much
	// faster than elections time out (section 5.6), so clocks and delays
	// have to be sane again too.
	w.Stop()
	c.Heal()
	c.SetDropRate(0)
	c.SetClockSkew(0)
	c.SetDelay(1, int64(cfg.ElectionTick))
	for _, n := range c.Nodes() {
		c.Resume(n.ID)
		c.Restart(n.ID)
	}
	deadline := c.Now() + 20_000
	for w.Outstanding() > 0 && c.Now() < deadline {
		c.RunFor(50)
	}
	c.RunFor(2000) // let followers learn the final commit index
	rep.SimMs = c.Now()
	rep.Ops, rep.Attempts = w.Completed, w.Attempts
	rep.Stats = c.Stats
	rep.Checks = c.Checker.Counts

	c.Checker.CheckLogMatching(c)
	rep.Violations = c.Checker.Violations
	switch {
	case len(rep.Violations) > 0:
		rep.Failure = "safety violation: " + rep.Violations[0]
	case w.Outstanding() > 0:
		rep.Failure = fmt.Sprintf("liveness: %d client operations still pending 20s after the network healed", w.Outstanding())
	default:
		rep.Failure = convergence(c)
	}
	if rep.Failure == "" && sc.LinCheck {
		res := lincheck.CheckKV(w.History, 5_000_000)
		rep.Lin = res.Verdict
		if res.Verdict == lincheck.Illegal {
			rep.Failure = "client history is not linearizable; smallest failing key history:\n" + formatHistory(res.Failed)
		}
	}
	rep.OK = rep.Failure == ""
	return rep
}

// convergence requires every replica to have applied the same commit index
// and to hold identical key-value state.
func convergence(c *Cluster) string {
	var ref *Node
	for _, n := range c.Nodes() {
		if !n.Up() {
			return fmt.Sprintf("node %d is down after recovery", n.ID)
		}
		if ref == nil {
			ref = n
			continue
		}
		a, b := ref.Replica.Store(), n.Replica.Store()
		if a.Applied != b.Applied {
			return fmt.Sprintf("replicas did not converge: node %d applied %d, node %d applied %d", ref.ID, a.Applied, n.ID, b.Applied)
		}
		if !maps.Equal(a.Data, b.Data) {
			return fmt.Sprintf("replicas diverged: node %d and node %d hold different data at index %d", ref.ID, n.ID, a.Applied)
		}
	}
	if c.Leader() == 0 {
		return "no leader after recovery"
	}
	return ""
}

func formatHistory(h []lincheck.KVOp) string {
	h = slices.Clone(h)
	slices.SortFunc(h, func(a, b lincheck.KVOp) int { return int(a.Call - b.Call) })
	var b strings.Builder
	for _, o := range h {
		fmt.Fprintf(&b, "  client %d  [%6d, %6d]  %-6s %s %q", o.Client, o.Call, o.Return, o.Input.Kind, o.Input.Key, o.Input.Value)
		if o.Input.Kind == "get" {
			fmt.Fprintf(&b, " -> %q found=%v", o.Output.Value, o.Output.Found)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// chaosMonkey injects random faults at random intervals.
type chaosMonkey struct {
	c               *Cluster
	maxDrop         float64
	defaultMaxDelay int64
	stopped         bool
}

func (m *chaosMonkey) schedule() {
	m.c.After(50+m.c.rng.Int64N(400), m.act)
}

func (m *chaosMonkey) act() {
	if m.stopped {
		return
	}
	c, rng := m.c, m.c.rng
	var up, down []int
	for _, n := range c.Nodes() {
		if n.Up() {
			up = append(up, n.ID)
		} else {
			down = append(down, n.ID)
		}
	}
	pick := func(ids []int) int {
		// Favor the leader: that is where the interesting bugs live.
		if l := c.Leader(); l != 0 && slices.Contains(ids, l) && rng.IntN(2) == 0 {
			return l
		}
		return ids[rng.IntN(len(ids))]
	}
	switch p := rng.IntN(100); {
	case p < 15 && len(up) > 0:
		c.Crash(pick(up))
	case p < 30 && len(up) > 0:
		// Bounce: crash and come straight back, possibly mid-election,
		// so anything not persisted before a reply is forgotten.
		id := pick(up)
		c.Crash(id)
		c.After(rng.Int64N(30), func() {
			if !m.stopped {
				c.Restart(id)
			}
		})
	case p < 45 && len(down) > 0:
		c.Restart(down[rng.IntN(len(down))])
	case p < 55:
		// Cut the leader (plus maybe one follower) off from the rest.
		l := c.Leader()
		if l == 0 {
			break
		}
		minority := []int{l}
		var rest []int
		for _, id := range c.peers {
			if id != l {
				rest = append(rest, id)
			}
		}
		rng.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		if len(rest) >= 4 && rng.IntN(2) == 0 {
			minority, rest = append(minority, rest[0]), rest[1:]
		}
		c.Partition(minority, rest)
	case p < 68:
		ids := slices.Clone(c.peers)
		rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		cut := 1 + rng.IntN(len(ids)-1)
		if rng.IntN(4) == 0 && len(ids) >= 3 {
			cut2 := cut + rng.IntN(len(ids)-cut)
			c.Partition(ids[:cut], ids[cut:cut2], ids[cut2:])
		} else {
			c.Partition(ids[:cut], ids[cut:])
		}
	case p < 78 && len(up) > 0:
		id := pick(up)
		c.Pause(id)
		c.After(50+rng.Int64N(400), func() { c.Resume(id) })
	case p < 88:
		c.Heal()
	case p < 95:
		c.SetDropRate(rng.Float64() * m.maxDrop)
	default:
		c.SetDelay(1, 1+rng.Int64N(3*m.defaultMaxDelay))
	}
	m.schedule()
}
