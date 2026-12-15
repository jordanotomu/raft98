// Package dashboard runs a simulated raft98 cluster in slow motion and serves
// a browser UI that shows it: every node's state, every message on the wire,
// and controls to crash nodes, split the network and write to the store.
//
// The simulation belongs to a single goroutine (Demo.Run). HTTP handlers send
// it functions to run, and it hands each finished Frame to every connected
// browser without waiting for any of them, so neither a slow tab nor a second
// one can hold the cluster up.
package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/raft"
	"github.com/jordanotomu/raft98/sim"
)

// Options configures a Demo.
type Options struct {
	Seed  uint64
	Speed float64 // simulated time per wall-clock time; default 1/40
}

// Speed limits.
const (
	MinSpeed     = 1.0 / 400
	MaxSpeed     = 10.0
	defaultSpeed = 1.0 / 40

	frameEvery = 50 * time.Millisecond
)

// Demo is a simulated cluster with an audience.
type Demo struct {
	seed uint64
	c    *sim.Cluster
	cmds chan func()

	// Everything below belongs to the Run goroutine.
	now       float64 // simulated ms; the cluster's own clock is whole ms
	speed     float64
	running   bool
	split     bool
	sides     []int
	loss      float64
	autoWrite bool
	seq       uint64 // commands carried out
	dirty     bool   // something changed while the clock stood still

	msgs    []Wire
	hidden  int
	events  []LogEvent // ring of the last maxEvents
	fresh   int        // how many of events are newer than the last frame
	eventID uint64
	ops     []*operation // oldest first
	client  *client
	prev    []logView // each node's log at the last frame, to spot rewrites
	subs    map[*subscriber]struct{}
}

type logView struct {
	up        bool
	snapIndex uint64
	commit    uint64
	terms     []uint64
	restored  uint64 // index of a snapshot installed since the last frame
}

// New creates a Demo. Call Run to start it.
func New(o Options) *Demo {
	if o.Speed == 0 {
		o.Speed = defaultSpeed
	}
	d := &Demo{
		seed:  o.Seed,
		speed: min(max(o.Speed, MinSpeed), MaxSpeed),
		cmds:  make(chan func()),
		subs:  map[*subscriber]struct{}{},
	}
	d.reset()
	return d
}

// reset replaces the cluster with a brand-new one.
func (d *Demo) reset() {
	d.c = nil // silences hooks while the new cluster boots
	c := sim.New(sim.Config{
		Seed:  d.seed,
		Nodes: 5,
		// The paper's example timing: elections time out after 150 to
		// 300 ms, and heartbeats come several times faster.
		TickMs:        10,
		ElectionTick:  15,
		HeartbeatTick: 5,
		MinDelayMs:    12,
		MaxDelayMs:    28,
		SnapshotEvery: 20,
		DisableChecks: true, // the checker's history grows for as long as it runs
		Hooks: sim.Hooks{
			OnMessage: d.onMessage,
			OnEvent:   d.onEvent,
			OnApply:   d.onApply,
			OnRestore: d.onRestore,
		},
	})
	d.seed++ // a second reset should not replay the first
	d.c = c
	d.now, d.running, d.autoWrite = 0, true, true
	d.split, d.sides, d.loss = false, make([]int, 5), 0
	d.msgs, d.hidden, d.events, d.fresh, d.ops = nil, 0, nil, 0, nil
	d.prev = make([]logView, 5)
	d.client = newClient(d)
	d.client.autoLoop()
}

// Run drives the simulation until ctx ends.
func (d *Demo) Run(ctx context.Context) {
	t := time.NewTicker(frameEvery)
	defer t.Stop()
	defer d.dropAll()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case fn := <-d.cmds:
			fn()
		case now := <-t.C:
			// After the machine sleeps, carry on rather than catch up.
			elapsed := min(now.Sub(last), 5*frameEvery)
			last = now
			if d.running {
				d.now += elapsed.Seconds() * 1000 * d.speed
				d.c.RunUntil(int64(d.now))
				d.dirty = true
			}
			if d.dirty {
				d.publish()
			}
		}
	}
}

// do runs fn on the simulation goroutine and waits for it. It returns the
// command's sequence number: frames with at least that Seq show its effects,
// so a browser knows when what it sees includes what it asked for.
func (d *Demo) do(ctx context.Context, fn func() error) (uint64, error) {
	type result struct {
		seq uint64
		err error
	}
	ch := make(chan result, 1)
	select {
	case d.cmds <- func() {
		err := fn()
		d.seq++
		d.dirty = true
		ch <- result{d.seq, err}
	}:
		r := <-ch
		return r.seq, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// step runs until the next thing worth seeing: a message sent, delivered or
// lost. Timer ticks on their own are skipped.
func (d *Demo) step() {
	d.running = false
	seen := func() uint64 {
		s := d.c.Stats
		return s.Messages + s.Delivered + s.Dropped + uint64(s.Elections)
	}
	before, sent := seen(), len(d.msgs)+d.hidden
	for range 5000 {
		if !d.c.Step() || seen() != before || len(d.msgs)+d.hidden != sent {
			break
		}
	}
	d.now = float64(d.c.Now())
}

func (d *Demo) partition(sides []int) error {
	if len(sides) != len(d.sides) {
		return fmt.Errorf("need a side for each of the %d nodes", len(d.sides))
	}
	var a, b []int
	for i, s := range sides {
		switch s {
		case 0:
			a = append(a, i+1)
		case 1:
			b = append(b, i+1)
		default:
			return errors.New("a side is 0 (A) or 1 (B)")
		}
	}
	if len(a) == 0 || len(b) == 0 {
		return errors.New("put at least one node on each side")
	}
	d.c.Partition(a, b)
	d.split, d.sides = true, slices.Clone(sides)
	d.log(kindFault, 0, "The network splits: %s on side A, %s on side B. Nothing crosses between them.", nodeList(a), nodeList(b))
	return nil
}

func (d *Demo) heal() {
	if !d.split {
		return
	}
	d.c.Heal()
	d.split, d.sides = false, make([]int, len(d.sides))
	d.log(kindFault, 0, "The network is whole again. Every node can reach every other.")
}

func (d *Demo) setLoss(p float64) error {
	if p < 0 || p > 0.5 {
		return errors.New("loss must be between 0 and 0.5")
	}
	if p == d.loss {
		return nil
	}
	d.loss = p
	d.c.SetDropRate(p)
	d.log(kindFault, 0, "The network now loses %d%% of messages between nodes.", int(p*100+0.5))
	return nil
}

func (d *Demo) checkNode(id int) error {
	if id < 1 || id > len(d.c.Nodes()) {
		return fmt.Errorf("there is no node %d", id)
	}
	return nil
}

// ---------------------------------------------------------------------------
// What the cluster reports

func (d *Demo) log(kind string, node int, format string, args ...any) {
	d.eventID++
	d.events = append(d.events, LogEvent{ID: d.eventID, At: d.c.Now(), Kind: kind, Node: node, Text: fmt.Sprintf(format, args...)})
	d.fresh++
	if len(d.events) > maxEvents {
		d.events = slices.Clone(d.events[len(d.events)-maxEvents*3/4:])
		d.fresh = min(d.fresh, len(d.events))
	}
}

func (d *Demo) onMessage(m sim.MessageEvent) {
	if len(d.msgs) < maxWire && len(d.subs) > 0 {
		d.msgs = append(d.msgs, Wire{
			ID: m.ID, Type: m.Type, From: m.From, To: m.To, Term: m.Term, N: m.Entries,
			OK: m.OK, Sent: m.SentAt, Due: m.DeliverAt, Lost: m.Dropped, Label: m.Label,
		})
	} else {
		d.hidden++
	}
	if d.c == nil || m.From == 0 || m.To == 0 {
		return
	}
	from := d.c.Node(m.From)
	if !from.Up() {
		return
	}
	switch m.Msg.Type {
	case raft.MsgVoteResp:
		st := from.Replica.Raft().Status()
		switch {
		case m.OK:
			d.log(kindElection, m.From, "Node %d votes for node %d in term %d.", m.From, m.To, m.Term)
		case d.stale(m):
			d.log(kindElection, m.From, "Node %d refuses node %d: it has moved on to term %d.", m.From, m.To, m.Term)
		case st.Vote == m.From:
			d.log(kindElection, m.From, "Node %d refuses node %d: it already voted for itself in term %d.", m.From, m.To, m.Term)
		case st.Vote != raft.None && st.Vote != m.To:
			d.log(kindElection, m.From, "Node %d refuses node %d: it already voted for node %d in term %d.", m.From, m.To, st.Vote, m.Term)
		case st.Vote == raft.None:
			d.log(kindElection, m.From, "Node %d refuses node %d: its own log is more up to date.", m.From, m.To)
		}
	case raft.MsgAppResp:
		switch {
		case m.OK:
		case d.stale(m):
			d.log(kindLeader, m.From, "Node %d turns node %d away: the cluster has moved on to term %d.", m.From, m.To, m.Term)
		case m.Msg.RejectIndex > 0:
			d.log(kindLog, m.From, "Node %d cannot add to its log: it does not match node %d's at entry %d. The leader will back up.", m.From, m.To, m.Msg.RejectIndex)
		}
	}
}

// stale reports whether m answers a request from an earlier term.
func (d *Demo) stale(m sim.MessageEvent) bool {
	to := d.c.Node(m.To)
	return to.Up() && to.Replica.Raft().Term() < m.Term
}

func (d *Demo) onEvent(e sim.Event) {
	if d.c == nil {
		return
	}
	switch e.Kind {
	case sim.EventElection:
		d.log(kindElection, e.Node, "Node %d has not heard from a leader in time. It stands for election in term %d.", e.Node, e.Term)
	case sim.EventLeader:
		votes := d.c.Node(e.Node).Replica.Raft().Votes()
		d.log(kindLeader, e.Node, "Node %d is the leader for term %d, elected by %s.", e.Node, e.Term, nodeList(votes))
	case sim.EventStepDown:
		d.log(kindLeader, e.Node, "%s.", strings.ToUpper(e.Text[:1])+e.Text[1:])
	case sim.EventCrash:
		d.log(kindFault, e.Node, "Node %d crashes. It loses its memory and keeps its disk.", e.Node)
	case sim.EventRestart:
		d.log(kindFault, e.Node, "Node %d restarts as a follower, with term %d and its log read back from disk.", e.Node, e.Term)
	}
}

func (d *Demo) onApply(id int, e raft.Entry) {
	if d.c == nil {
		return
	}
	n := d.c.Node(id)
	if !n.Up() || n.Replica.Raft().Role() != raft.Leader {
		return
	}
	if e.Data == nil {
		d.log(kindLog, id, "Node %d commits entry %d, the empty entry that opens term %d.", id, e.Index, e.Term)
		return
	}
	copies := 1
	for _, p := range n.Replica.Raft().Progress() {
		if p.Match >= e.Index {
			copies++
		}
	}
	d.log(kindLog, id, "Node %d commits entry %d, %s. It is on %d of %d nodes.", id, e.Index, command(e), copies, len(d.c.Nodes()))
}

func (d *Demo) onRestore(id int, s raft.Snapshot) {
	if d.c == nil || !d.c.Node(id).Up() {
		return // read back from its own disk at boot
	}
	d.prev[id-1].restored = s.Index
	d.log(kindSnapshot, id, "Node %d is too far behind for the leader's log. It loads a snapshot of everything through entry %d.", id, s.Index)
}

// diffLogs reports log entries that were replaced and logs that were
// compacted since the last frame.
func (d *Demo) diffLogs(views []NodeView) {
	for i, n := range d.c.Nodes() {
		p := &d.prev[i]
		cur := logView{up: n.Up()}
		if n.Up() {
			r := n.Replica.Raft()
			st := views[i].Status
			cur.snapIndex, cur.commit = st.SnapIndex, st.Commit
			for _, e := range r.Entries(st.SnapIndex+1, st.LastIndex+1) {
				cur.terms = append(cur.terms, e.Term)
			}
			if p.up {
				var gone []uint64
				for k, t := range p.terms {
					idx := p.snapIndex + 1 + uint64(k)
					if idx <= p.commit || idx <= st.SnapIndex {
						continue
					}
					if now, ok := r.EntryTerm(idx); !ok || now != t {
						gone = append(gone, idx)
					}
				}
				if len(gone) > 0 {
					what := fmt.Sprintf("entry %d", gone[0])
					if len(gone) > 1 {
						what = fmt.Sprintf("entries %d to %d", gone[0], gone[len(gone)-1])
					}
					d.log(kindLog, n.ID, "Node %d throws away %s: never committed, and the new leader has something else there.", n.ID, what)
				}
				if st.SnapIndex > p.snapIndex && p.restored != st.SnapIndex {
					d.log(kindSnapshot, n.ID, "Node %d folds entries through %d into a snapshot and drops them from its log.", n.ID, st.SnapIndex)
				}
			}
		}
		*p = cur
	}
}

func command(e raft.Entry) string {
	op, ok := decode(e)
	if !ok {
		return "(empty)"
	}
	return describe(op)
}

// decode returns the command in an entry, or false for an empty entry.
func decode(e raft.Entry) (op kv.Op, ok bool) {
	if e.Data == nil {
		return op, false
	}
	if err := json.Unmarshal(e.Data, &op); err != nil {
		panic(err) // the state machine would have refused it already
	}
	return op, true
}

func nodeList(ids []int) string {
	var b strings.Builder
	b.WriteString("node")
	if len(ids) != 1 {
		b.WriteString("s")
	}
	for i, id := range ids {
		switch {
		case i == 0:
			b.WriteString(" ")
		case i == len(ids)-1:
			b.WriteString(" and ")
		default:
			b.WriteString(", ")
		}
		fmt.Fprint(&b, id)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Views

func (d *Demo) view(n *sim.Node) NodeView {
	var v NodeView
	var all []raft.Entry
	if n.Up() {
		r := n.Replica.Raft()
		v = NodeView{Status: r.Status(), Up: true, Votes: r.Votes()}
		all = r.Entries(v.SnapIndex+1, v.LastIndex+1)
	} else {
		disk, err := n.Storage.Load()
		if err != nil {
			panic(err)
		}
		v = NodeView{Status: raft.Status{
			ID: n.ID, RoleName: "down", Term: disk.HardState.Term, Vote: disk.HardState.Vote,
			SnapIndex: disk.Snapshot.Index, SnapTerm: disk.Snapshot.Term,
			LastIndex: disk.Snapshot.Index, LastTerm: disk.Snapshot.Term,
		}}
		all = disk.Entries
		if len(all) > 0 {
			v.LastIndex, v.LastTerm = all[len(all)-1].Index, all[len(all)-1].Term
		}
	}
	all = all[max(0, len(all)-tailLen):]
	v.First, v.Tail = v.LastIndex+1-uint64(len(all)), make([]Cell, 0, len(all))
	for _, e := range all {
		c := Cell{Term: e.Term}
		if op, ok := decode(e); ok {
			c.Key, c.Value, c.Delete = op.Key, op.Value, op.Kind == kv.OpDelete
		}
		v.Tail = append(v.Tail, c)
	}
	return v
}

func (d *Demo) detail(id int) Detail {
	n := d.c.Node(id)
	det := Detail{NodeView: d.view(n), Entries: []EntryView{}, Data: []KeyValue{}}
	var all []raft.Entry
	if n.Up() {
		r := n.Replica.Raft()
		all = r.Entries(det.SnapIndex+1, det.LastIndex+1)
		det.Progress = r.Progress()
		data := n.Replica.Store().Data
		for _, k := range slices.Sorted(maps.Keys(data)) {
			det.Data = append(det.Data, KeyValue{k, data[k]})
		}
	} else {
		disk, _ := n.Storage.Load()
		all = disk.Entries
	}
	for _, e := range slices.Backward(all[max(0, len(all)-200):]) {
		det.Entries = append(det.Entries, EntryView{Index: e.Index, Term: e.Term, Command: command(e), Committed: n.Up() && e.Index <= det.Commit})
	}
	return det
}

func (d *Demo) frame(full bool, views []NodeView) Frame {
	f := Frame{
		Full: full, Seq: d.seq, T: d.now, Speed: d.speed, Running: d.running,
		Split: d.split, Sides: d.sides, Loss: d.loss, AutoWrite: d.autoWrite,
		Nodes: views,
	}
	if full {
		cfg := d.c.Config()
		f.Timing = &Timing{
			TickMs:        cfg.TickMs,
			ElectionMinMs: int64(cfg.ElectionTick) * cfg.TickMs,
			ElectionMaxMs: int64(2*cfg.ElectionTick-1) * cfg.TickMs,
			HeartbeatMs:   int64(cfg.HeartbeatTick) * cfg.TickMs,
			DelayMinMs:    cfg.MinDelayMs, DelayMaxMs: cfg.MaxDelayMs,
			SnapshotEvery: cfg.SnapshotEvery,
		}
		f.Events = d.events
		for _, o := range d.ops {
			f.Ops = append(f.Ops, o.view)
		}
		return f
	}
	f.Msgs, f.Hidden = d.msgs, d.hidden
	f.Events = d.events[len(d.events)-d.fresh:]
	for _, o := range d.ops {
		if o.changed {
			f.Ops = append(f.Ops, o.view)
		}
	}
	return f
}

func (d *Demo) views() []NodeView {
	out := make([]NodeView, 0, len(d.c.Nodes()))
	for _, n := range d.c.Nodes() {
		out = append(out, d.view(n))
	}
	return out
}
