package sim

import (
	"fmt"

	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/lincheck"
)

// WorkloadConfig describes simulated clients.
type WorkloadConfig struct {
	Clients   int      // concurrent clients; default 4
	Keys      []string // key space; default a, b, c
	ThinkMs   int64    // pause between a client's operations; default 5
	TimeoutMs int64    // per-attempt timeout before trying another node; default 100
}

// Workload drives closed-loop clients against a cluster and records every
// completed operation for the linearizability checker. Each client has one
// operation in flight at a time and retries it (same client ID and sequence
// number) until it succeeds, so exactly-once dedup is exercised by every
// timeout, dropped reply and leader change.
type Workload struct {
	c       *Cluster
	cfg     WorkloadConfig
	clients []*client
	stopped bool

	History   []lincheck.KVOp
	Attempts  int // requests sent, including retries
	Completed int
}

type client struct {
	w        *Workload
	n        int
	clientID uint64
	seq      uint64
	target   int
	attempt  int
	busy     bool
	cur      kv.Op
	callAt   int64
	counter  int
}

// NewWorkload creates clients; call Start to begin issuing operations.
func NewWorkload(c *Cluster, cfg WorkloadConfig) *Workload {
	if cfg.Clients == 0 {
		cfg.Clients = 4
	}
	if len(cfg.Keys) == 0 {
		cfg.Keys = []string{"a", "b", "c"}
	}
	if cfg.ThinkMs == 0 {
		cfg.ThinkMs = 5
	}
	if cfg.TimeoutMs == 0 {
		cfg.TimeoutMs = 100
	}
	w := &Workload{c: c, cfg: cfg}
	for i := range cfg.Clients {
		w.clients = append(w.clients, &client{
			w:        w,
			n:        i + 1,
			clientID: uint64(1000 + i + 1),
			target:   1 + c.rng.IntN(c.cfg.Nodes),
		})
	}
	return w
}

// Start begins issuing operations.
func (w *Workload) Start() {
	for _, cl := range w.clients {
		w.c.After(w.c.rng.Int64N(w.cfg.ThinkMs+1), cl.next)
	}
}

// Stop prevents new operations; in-flight ones keep retrying to completion.
func (w *Workload) Stop() { w.stopped = true }

// Outstanding returns the number of operations still in flight.
func (w *Workload) Outstanding() int {
	n := 0
	for _, cl := range w.clients {
		if cl.busy {
			n++
		}
	}
	return n
}

func (cl *client) next() {
	w, c := cl.w, cl.w.c
	if w.stopped {
		return
	}
	cl.counter++
	op := kv.Op{Key: w.cfg.Keys[c.rng.IntN(len(w.cfg.Keys))], ClientID: cl.clientID}
	switch p := c.rng.IntN(100); {
	case p < 40:
		op.Kind = kv.OpGet
	case p < 70:
		op.Kind = kv.OpAppend
		op.Value = fmt.Sprintf("%d.%d,", cl.n, cl.counter) // unique: duplicates are visible
	case p < 90:
		op.Kind = kv.OpPut
		op.Value = fmt.Sprintf("p%d.%d", cl.n, cl.counter)
	default:
		op.Kind = kv.OpDelete
	}
	if op.Kind != kv.OpGet {
		cl.seq++
		op.Seq = cl.seq
	}
	cl.cur, cl.callAt, cl.busy = op, c.now, true
	cl.send()
}

func (cl *client) send() {
	w, c := cl.w, cl.w.c
	cl.attempt++
	a := cl.attempt
	w.Attempts++
	c.Submit(cl.target, cl.cur, func(res kv.Result) { cl.onResult(a, res) })
	c.After(w.cfg.TimeoutMs, func() {
		if cl.attempt == a && cl.busy {
			cl.retry(0, cl.otherNode())
		}
	})
}

// retry invalidates the current attempt and sends again after delay.
func (cl *client) retry(delay int64, target int) {
	cl.attempt++
	a := cl.attempt
	cl.target = target
	cl.w.c.After(delay, func() {
		if cl.attempt == a {
			cl.send()
		}
	})
}

func (cl *client) otherNode() int {
	n := cl.w.c.cfg.Nodes
	return 1 + (cl.target+cl.w.c.rng.IntN(n-1))%n
}

func (cl *client) onResult(a int, res kv.Result) {
	w, c := cl.w, cl.w.c
	if a != cl.attempt || !cl.busy {
		return // a reply to an attempt we already gave up on
	}
	switch res.Err {
	case kv.OK:
		out := lincheck.KVOutput{}
		if cl.cur.Kind == kv.OpGet {
			out = lincheck.KVOutput{Value: res.Value, Found: res.Found}
		}
		w.History = append(w.History, lincheck.KVOp{
			Client: cl.n,
			Input:  lincheck.KVInput{Kind: string(cl.cur.Kind), Key: cl.cur.Key, Value: cl.cur.Value},
			Output: out,
			Call:   cl.callAt,
			Return: c.now,
		})
		w.Completed++
		cl.busy = false
		c.After(w.cfg.ThinkMs, cl.next)
	default:
		target := cl.otherNode()
		if res.Leader != 0 {
			target = res.Leader
		}
		cl.retry(5+c.rng.Int64N(10), target)
	}
}
