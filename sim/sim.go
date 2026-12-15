// Package sim is a deterministic discrete-event simulator for a raft98
// cluster.
//
// Every node, message and client lives in one goroutine and one logical
// clock. Randomness (election timeouts, message delay, loss, duplication,
// fault schedules) comes from a single seeded PCG source, and events that
// fire at the same instant are ordered by a sequence number, so a run is a
// pure function of its seed: a failing seed replays exactly, every time.
//
// Network implements raft.Transport. A Cluster can crash and restart nodes
// (volatile state is discarded, MemoryStorage survives), partition the
// network into groups, and change loss and delay on the fly. A Checker
// watches every step for violations of Raft's safety properties.
package sim

import (
	"container/heap"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/raft"
)

// Config describes a simulated cluster. Times are in simulated milliseconds.
type Config struct {
	Seed          uint64
	Nodes         int     // default 5
	TickMs        int64   // length of one Raft tick; default 10
	ElectionTick  int     // default 10 ticks
	HeartbeatTick int     // default 2 ticks
	MinDelayMs    int64   // default 1
	MaxDelayMs    int64   // default 10
	DropRate      float64 // probability a message is lost
	DupRate       float64 // probability a message is delivered twice
	SnapshotEvery uint64  // compact the log every N applied entries; 0 = never
	MaxEntries    int     // max entries per AppendEntries; default 64
	// CrashAfterSend is the probability that a node crashes immediately
	// after sending a message (and restarts up to 30ms later). Vote grants
	// are 20x and successful AppendEntries acks 5x more likely to be crash
	// points: those are the replies that promise something durable.
	CrashAfterSend float64
	// ClockSkew makes clocks run at different speeds: each time a node
	// starts, its tick lasts between TickMs/(1+ClockSkew) and
	// TickMs*(1+ClockSkew). A leader with a slow clock stays convinced it
	// leads long after the others have replaced it.
	ClockSkew float64
	// MaxEvents aborts the run (by panicking with ErrEventBudget) after this
	// many events, so a livelock fails a test instead of hanging it.
	MaxEvents uint64
	// DisableChecks turns off the per-step safety checker (the dashboard
	// runs for hours and does not need it).
	DisableChecks bool
	// Hooks receive a live feed of the simulation. Optional.
	Hooks Hooks
}

// Hooks observe a running cluster.
type Hooks struct {
	// OnMessage is called when a message is sent (or lost at send time).
	OnMessage func(MessageEvent)
	// OnEvent is called on elections, crashes, restarts, partitions and
	// other notable events.
	OnEvent func(Event)
	// OnApply is called for every entry a node applies, OnRestore when a
	// node installs a snapshot (from disk at boot, or from the leader).
	OnApply   func(id int, e raft.Entry)
	OnRestore func(id int, s raft.Snapshot)
}

// EventKind classifies an Event.
type EventKind string

// Event kinds.
const (
	EventElection  EventKind = "election" // a node became a candidate
	EventLeader    EventKind = "leader"   // a candidate won
	EventStepDown  EventKind = "stepdown" // a leader became a follower
	EventCrash     EventKind = "crash"
	EventRestart   EventKind = "restart"
	EventPause     EventKind = "pause"
	EventResume    EventKind = "resume"
	EventPartition EventKind = "partition"
	EventHeal      EventKind = "heal"
)

// Event is something notable that happened to a node (or, with Node 0, to the
// network) at a simulated time.
type Event struct {
	At   int64
	Kind EventKind
	Node int
	Term uint64
	Text string
}

// MessageEvent describes one message on the simulated wire.
type MessageEvent struct {
	ID        uint64       `json:"id"`
	Msg       raft.Message `json:"-"`
	Type      string       `json:"type"`
	From      int          `json:"from"`
	To        int          `json:"to"`
	Term      uint64       `json:"term"`
	Entries   int          `json:"entries"`
	OK        bool         `json:"ok"` // vote granted / append succeeded
	SentAt    int64        `json:"sentAt"`
	DeliverAt int64        `json:"deliverAt"`
	Dropped   bool         `json:"dropped"`
	Label     string       `json:"label,omitempty"` // client operation, for ClientRequest/ClientReply
}

type event struct {
	at  int64
	seq uint64
	fn  func()
}

type eventQueue []*event

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].at != q[j].at {
		return q[i].at < q[j].at
	}
	return q[i].seq < q[j].seq
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(x any)   { *q = append(*q, x.(*event)) }
func (q *eventQueue) Pop() any {
	old := *q
	e := old[len(old)-1]
	*q = old[:len(old)-1]
	return e
}

// Node is one simulated server.
type Node struct {
	ID          int
	Storage     *raft.MemoryStorage
	Replica     *kv.Replica // nil while crashed
	incarnation int
	tickMs      int64
	paused      bool
	held        []func() // events that arrived while paused
}

// Paused reports whether the node is frozen by Pause.
func (n *Node) Paused() bool { return n.paused }

// Up reports whether the node is running.
func (n *Node) Up() bool { return n.Replica != nil }

// Cluster is a simulated raft98 cluster.
type Cluster struct {
	cfg     Config
	rng     *rand.Rand
	now     int64
	seq     uint64
	queue   eventQueue
	nodes   []*Node
	group   []int // partition group of node i+1
	msgID   uint64
	peers   []int
	roles   []roleKey // last role/term reported per node, for event logging
	Net     *Network
	Checker *Checker
	Stats   Stats
}

// Stats counts what happened during a run.
type Stats struct {
	Events, Messages, Dropped, Delivered  uint64
	Crashes, Restarts, Partitions, Pauses int
	Elections                             int
}

// New creates a cluster with every node up.
func New(cfg Config) *Cluster {
	if cfg.Nodes == 0 {
		cfg.Nodes = 5
	}
	if cfg.TickMs == 0 {
		cfg.TickMs = 10
	}
	if cfg.ElectionTick == 0 {
		cfg.ElectionTick = 10
	}
	if cfg.HeartbeatTick == 0 {
		cfg.HeartbeatTick = 2
	}
	if cfg.MinDelayMs == 0 && cfg.MaxDelayMs == 0 {
		cfg.MinDelayMs, cfg.MaxDelayMs = 1, 10
	}
	c := &Cluster{
		cfg:   cfg,
		rng:   rand.New(rand.NewPCG(cfg.Seed, 0x5eed0fa7f)),
		group: make([]int, cfg.Nodes),
		roles: make([]roleKey, cfg.Nodes),
	}
	c.Net = &Network{c: c}
	if !cfg.DisableChecks {
		c.Checker = newChecker()
	}
	for i := 1; i <= cfg.Nodes; i++ {
		c.peers = append(c.peers, i)
		c.nodes = append(c.nodes, &Node{ID: i, Storage: raft.NewMemoryStorage()})
	}
	for _, n := range c.nodes {
		c.boot(n)
	}
	return c
}

// Config returns the cluster's configuration.
func (c *Cluster) Config() Config { return c.cfg }

// Now returns the current simulated time in milliseconds.
func (c *Cluster) Now() int64 { return c.now }

// Nodes returns the cluster's nodes, indexed by ID-1.
func (c *Cluster) Nodes() []*Node { return c.nodes }

// Node returns the node with the given ID.
func (c *Cluster) Node(id int) *Node { return c.nodes[id-1] }

// Rand returns the cluster's seeded random source, for deterministic
// workloads and fault schedules.
func (c *Cluster) Rand() *rand.Rand { return c.rng }

// After schedules fn to run d milliseconds from now.
func (c *Cluster) After(d int64, fn func()) {
	c.seq++
	heap.Push(&c.queue, &event{at: c.now + d, seq: c.seq, fn: fn})
}

// ErrEventBudget is the panic value when a run exceeds Config.MaxEvents.
var ErrEventBudget = errors.New("sim: event budget exhausted (message storm or livelock?)")

// Step runs the next event. It returns false if no events are pending.
func (c *Cluster) Step() bool {
	if len(c.queue) == 0 {
		return false
	}
	if c.cfg.MaxEvents > 0 && c.Stats.Events >= c.cfg.MaxEvents {
		panic(fmt.Errorf("%w: %d events by t=%dms, %d messages", ErrEventBudget, c.Stats.Events, c.now, c.Stats.Messages))
	}
	e := heap.Pop(&c.queue).(*event)
	c.now = e.at
	c.Stats.Events++
	e.fn()
	return true
}

// RunUntil runs every event scheduled at or before t, then sets the clock to t.
func (c *Cluster) RunUntil(t int64) {
	for len(c.queue) > 0 && c.queue[0].at <= t {
		c.Step()
	}
	c.now = max(c.now, t)
}

// RunFor advances the simulation by d milliseconds.
func (c *Cluster) RunFor(d int64) { c.RunUntil(c.now + d) }

func (c *Cluster) event(kind EventKind, node int, term uint64, format string, args ...any) {
	if c.cfg.Hooks.OnEvent != nil {
		c.cfg.Hooks.OnEvent(Event{At: c.now, Kind: kind, Node: node, Term: term, Text: fmt.Sprintf(format, args...)})
	}
}

// boot starts (or restarts) a node from its storage.
func (c *Cluster) boot(n *Node) {
	n.incarnation++
	inc := n.incarnation
	if c.Checker != nil {
		c.Checker.onBoot(n) // before NewReplica, which may restore a snapshot
	}
	hooks := kv.Hooks{
		OnApply: func(id int, e raft.Entry) {
			if c.Checker != nil {
				c.Checker.onApply(id, e)
			}
			if c.cfg.Hooks.OnApply != nil {
				c.cfg.Hooks.OnApply(id, e)
			}
		},
		OnRestore: func(id int, s raft.Snapshot) {
			if c.Checker != nil {
				c.Checker.onRestore(id, s)
			}
			if c.cfg.Hooks.OnRestore != nil {
				c.cfg.Hooks.OnRestore(id, s)
			}
		},
	}
	rep, err := kv.NewReplica(kv.Config{
		ID:               n.ID,
		Peers:            c.peers,
		Storage:          n.Storage,
		Transport:        c.Net,
		ElectionTick:     c.cfg.ElectionTick,
		HeartbeatTick:    c.cfg.HeartbeatTick,
		SnapshotEvery:    c.cfg.SnapshotEvery,
		MaxEntriesPerMsg: c.cfg.MaxEntries,
		Rand:             rand.New(rand.NewPCG(c.rng.Uint64(), c.rng.Uint64())),
		Hooks:            hooks,
	})
	if err != nil {
		panic(err)
	}
	n.Replica = rep
	c.observe(n)
	n.tickMs = c.cfg.TickMs
	if skew := c.cfg.ClockSkew; skew > 0 {
		f := 1 + c.rng.Float64()*skew
		if c.rng.IntN(2) == 0 {
			f = 1 / f
		}
		n.tickMs = max(1, int64(float64(n.tickMs)*f))
	}
	// Random phase so nodes do not tick in lockstep.
	c.After(1+c.rng.Int64N(n.tickMs), func() { c.tick(n, inc) })
}

func (c *Cluster) tick(n *Node, inc int) {
	if n.incarnation != inc || !n.Up() {
		return
	}
	if !n.paused { // a frozen process's clock does not advance
		n.Replica.Tick()
		c.observe(n)
	}
	c.After(n.tickMs, func() { c.tick(n, inc) })
}

// observe runs the safety checker against n and reports role changes.
func (c *Cluster) observe(n *Node) {
	if !n.Up() {
		return
	}
	st := n.Replica.Raft().Status()
	if c.Checker != nil {
		c.Checker.observe(c, n, st)
	}
	key := roleKey{term: st.Term, role: st.Role, valid: true}
	if prev := c.roles[n.ID-1]; prev != key {
		c.roles[n.ID-1] = key
		switch {
		case st.Role == raft.Leader:
			c.Stats.Elections++
			c.event(EventLeader, n.ID, st.Term, "node %d is leader for term %d", n.ID, st.Term)
		case st.Role == raft.Candidate:
			c.event(EventElection, n.ID, st.Term, "node %d starts election for term %d", n.ID, st.Term)
		case prev.valid && prev.role == raft.Leader && st.Term == prev.term:
			c.event(EventStepDown, n.ID, st.Term, "node %d steps down: no answer from a majority", n.ID)
		case prev.valid && prev.role == raft.Leader:
			c.event(EventStepDown, n.ID, st.Term, "node %d steps down: it has seen term %d", n.ID, st.Term)
		}
	}
}

type roleKey struct {
	term  uint64
	role  raft.Role
	valid bool
}

// Crash stops a node, discarding all volatile state. Its storage survives.
func (c *Cluster) Crash(id int) {
	n := c.Node(id)
	if !n.Up() {
		return
	}
	n.Replica = nil
	n.paused, n.held = false, nil
	n.incarnation++
	c.roles[id-1] = roleKey{}
	c.Stats.Crashes++
	c.event(EventCrash, id, 0, "node %d crashed", id)
}

// Pause freezes a running node, as a long GC pause or a stopped VM would:
// its clock stops and incoming messages and requests queue up. A paused
// leader does not know it has been replaced until it resumes.
func (c *Cluster) Pause(id int) {
	n := c.Node(id)
	if !n.Up() || n.paused {
		return
	}
	n.paused = true
	c.Stats.Pauses++
	c.event(EventPause, id, 0, "node %d paused", id)
}

// Resume unfreezes a paused node and delivers what queued up, in a
// randomly shuffled order.
func (c *Cluster) Resume(id int) {
	n := c.Node(id)
	if !n.paused {
		return
	}
	n.paused = false
	held := n.held
	n.held = nil
	c.event(EventResume, id, 0, "node %d resumed with %d queued events", id, len(held))
	for _, fn := range held {
		c.After(c.rng.Int64N(5), fn)
	}
}

// Restart boots a crashed node from its storage.
func (c *Cluster) Restart(id int) {
	n := c.Node(id)
	if n.Up() {
		return
	}
	c.Stats.Restarts++
	disk := mustLoad(n.Storage)
	c.event(EventRestart, id, disk.HardState.Term, "node %d restarted (term %d, %d log entries on disk)", id,
		disk.HardState.Term, len(disk.Entries))
	c.boot(n)
}

func mustLoad(s raft.Storage) raft.PersistentState {
	st, err := s.Load()
	if err != nil {
		panic(err)
	}
	return st
}

// Partition splits the network: nodes can only talk to nodes in the same
// group. Nodes not listed form an extra group of their own.
func (c *Cluster) Partition(groups ...[]int) {
	for i := range c.group {
		c.group[i] = -1
	}
	for g, ids := range groups {
		for _, id := range ids {
			c.group[id-1] = g
		}
	}
	c.Stats.Partitions++
	c.event(EventPartition, 0, 0, "network partitioned: %v", groups)
}

// Heal removes any partition.
func (c *Cluster) Heal() {
	for i := range c.group {
		c.group[i] = 0
	}
	c.event(EventHeal, 0, 0, "network healed")
}

// Groups returns the current partition group of each node, indexed by ID-1.
func (c *Cluster) Groups() []int { return slices.Clone(c.group) }

// SetDropRate changes the message loss probability.
func (c *Cluster) SetDropRate(p float64) { c.cfg.DropRate = p }

// SetDelay changes the per-message delay range.
func (c *Cluster) SetDelay(minMs, maxMs int64) { c.cfg.MinDelayMs, c.cfg.MaxDelayMs = minMs, maxMs }

// SetClockSkew changes Config.ClockSkew. With 0 every running clock is
// corrected at once; otherwise nodes pick up a new speed when they restart.
func (c *Cluster) SetClockSkew(skew float64) {
	c.cfg.ClockSkew = skew
	if skew == 0 {
		for _, n := range c.nodes {
			n.tickMs = c.cfg.TickMs
		}
	}
}

func (c *Cluster) connected(a, b int) bool { return c.group[a-1] == c.group[b-1] }

// Leader returns the ID of an up node that believes it is leader in the
// highest term, or 0.
func (c *Cluster) Leader() int {
	best, bestTerm := 0, uint64(0)
	for _, n := range c.nodes {
		if n.Up() && n.Replica.Raft().Role() == raft.Leader && n.Replica.Raft().Term() >= bestTerm {
			best, bestTerm = n.ID, n.Replica.Raft().Term()
		}
	}
	return best
}

// Submit sends a client operation to node id after a network delay, and
// calls done with the result after another delay. If the node is down, or
// crashes before answering, done is never called.
//
// The request and reply are reported to Hooks.OnMessage as "ClientRequest"
// and "ClientReply" events with node ID 0 standing for the client.
func (c *Cluster) Submit(id int, op kv.Op, done func(kv.Result)) {
	d := c.delay()
	c.emitClient("ClientRequest", 0, id, d, op.String(), true)
	c.After(d, func() { c.arrive(id, op, done) })
}

// arrive hands a client request to node id.
func (c *Cluster) arrive(id int, op kv.Op, done func(kv.Result)) {
	n := c.Node(id)
	if !n.Up() {
		return
	}
	if n.paused {
		n.held = append(n.held, func() { c.arrive(id, op, done) })
		return
	}
	n.Replica.Submit(op, func(res kv.Result) {
		d := c.delay()
		label := string(res.Err)
		switch {
		case res.Err != kv.OK:
		case op.Kind != kv.OpGet:
			label = "ok"
		case res.Found:
			label = fmt.Sprintf("%q", res.Value)
		default:
			label = "not found"
		}
		c.emitClient("ClientReply", id, 0, d, label, res.Err == kv.OK)
		c.After(d, func() { done(res) })
	})
	c.observe(n)
}

func (c *Cluster) emitClient(typ string, from, to int, d int64, label string, ok bool) {
	if c.cfg.Hooks.OnMessage == nil {
		return
	}
	c.msgID++
	c.cfg.Hooks.OnMessage(MessageEvent{
		ID: c.msgID, Type: typ, From: from, To: to, OK: ok,
		SentAt: c.now, DeliverAt: c.now + d, Label: label,
	})
}

func (c *Cluster) delay() int64 {
	lo, hi := c.cfg.MinDelayMs, c.cfg.MaxDelayMs
	if hi <= lo {
		return lo
	}
	return lo + c.rng.Int64N(hi-lo+1)
}

// Network is the simulated network. It implements raft.Transport.
type Network struct{ c *Cluster }

var _ raft.Transport = (*Network)(nil)

// Send implements raft.Transport. The message is lost with probability
// DropRate (or if the endpoints are partitioned), otherwise delivered after
// a random delay, and possibly twice. Random delays reorder messages.
func (nw *Network) Send(m raft.Message) {
	c := nw.c
	c.Stats.Messages++
	c.msgID++
	ev := MessageEvent{
		ID: c.msgID, Msg: m, Type: m.Type.String(), From: m.From, To: m.To, Term: m.Term,
		Entries: len(m.Entries), OK: m.Granted || m.Success, SentAt: c.now,
	}
	if m.Snapshot != nil {
		ev.Entries = int(m.Snapshot.Index)
	}
	if c.rng.Float64() < c.cfg.DropRate || !c.connected(m.From, m.To) {
		c.Stats.Dropped++
		ev.Dropped = true
		ev.DeliverAt = c.now + c.delay()
		if c.cfg.Hooks.OnMessage != nil {
			c.cfg.Hooks.OnMessage(ev)
		}
		return
	}
	if p := c.cfg.CrashAfterSend; p > 0 {
		switch {
		case m.Type == raft.MsgVoteResp && m.Granted:
			p *= 20
		case m.Type == raft.MsgAppResp && m.Success:
			p *= 5
		}
		if c.rng.Float64() < p {
			from, back := m.From, c.rng.Int64N(30)
			c.After(0, func() {
				c.Crash(from)
				c.After(back, func() { c.Restart(from) })
			})
		}
	}
	copies := 1
	if c.rng.Float64() < c.cfg.DupRate {
		copies = 2
	}
	for i := range copies {
		d := c.delay()
		if i == 0 {
			ev.DeliverAt = c.now + d
			if c.cfg.Hooks.OnMessage != nil {
				c.cfg.Hooks.OnMessage(ev)
			}
		}
		c.After(d, func() { c.deliver(m) })
	}
}

func (c *Cluster) deliver(m raft.Message) {
	n := c.Node(m.To)
	// A partition that forms while a message is in flight also eats it.
	if !n.Up() || !c.connected(m.From, m.To) {
		c.Stats.Dropped++
		return
	}
	if n.paused {
		n.held = append(n.held, func() { c.deliver(m) })
		return
	}
	c.Stats.Delivered++
	n.Replica.Step(m)
	c.observe(n)
}
