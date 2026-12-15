package kv

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"

	"github.com/jordanotomu/raft98/raft"
)

// Config configures a Replica.
type Config struct {
	ID            int
	Peers         []int
	Storage       raft.Storage
	Transport     raft.Transport
	ElectionTick  int
	HeartbeatTick int
	// MaxEntriesPerMsg caps entries per AppendEntries (see raft.Config).
	MaxEntriesPerMsg int
	// SnapshotEvery compacts the log once this many entries have been
	// applied since the last snapshot. 0 disables snapshots.
	SnapshotEvery uint64
	// Rand seeds Raft's election timer. Optional.
	Rand *rand.Rand
	// Hooks lets observers (the simulator's safety checkers, the dashboard)
	// watch what the replica applies. Optional.
	Hooks Hooks
}

// Hooks are optional callbacks invoked synchronously by a Replica.
type Hooks struct {
	// OnApply is called for every committed entry, including no-ops,
	// in log order.
	OnApply func(id int, e raft.Entry)
	// OnRestore is called when the state machine is replaced by a snapshot.
	OnRestore func(id int, s raft.Snapshot)
	// OnSend is called for every outgoing message.
	OnSend func(m raft.Message)
}

type pendingWrite struct {
	term uint64
	op   Op
	done func(Result)
}

type waitingRead struct {
	index uint64
	key   string
	done  func(Result)
}

// Replica is one member of the replicated KV store: a Raft node plus the
// Store it drives. Like raft.Raft it is single-threaded and driven from
// outside (by the simulator, or by Server in real time). Completion callbacks
// passed to Submit run synchronously inside Tick, Step or Submit.
type Replica struct {
	id    int
	node  *raft.Raft
	store *Store
	tr    raft.Transport
	hooks Hooks
	every uint64

	writes   map[uint64]pendingWrite // by log index
	reads    map[uint64]waitingRead  // by read ID, awaiting a ReadState
	ready    []waitingRead           // confirmed, awaiting apply
	nextRead uint64

	lastTerm uint64
	lastRole raft.Role
}

// NewReplica creates a replica, restoring Raft state from cfg.Storage.
func NewReplica(cfg Config) (*Replica, error) {
	if cfg.Transport == nil {
		return nil, errors.New("kv: Transport is required")
	}
	node, err := raft.New(raft.Config{
		ID:               cfg.ID,
		Peers:            cfg.Peers,
		ElectionTick:     cfg.ElectionTick,
		HeartbeatTick:    cfg.HeartbeatTick,
		MaxEntriesPerMsg: cfg.MaxEntriesPerMsg,
		Storage:          cfg.Storage,
		Rand:             cfg.Rand,
	})
	if err != nil {
		return nil, err
	}
	r := &Replica{
		id:     cfg.ID,
		node:   node,
		store:  NewStore(),
		tr:     cfg.Transport,
		hooks:  cfg.Hooks,
		every:  cfg.SnapshotEvery,
		writes: map[uint64]pendingWrite{},
		reads:  map[uint64]waitingRead{},
	}
	r.lastTerm, r.lastRole = node.Term(), node.Role()
	r.process()
	return r, nil
}

// Raft exposes the underlying node for observers. Callers must not mutate it.
func (r *Replica) Raft() *raft.Raft { return r.node }

// Store exposes the state machine for observers. Callers must not mutate it.
func (r *Replica) Store() *Store { return r.store }

// Tick advances Raft's clock by one tick.
func (r *Replica) Tick() {
	r.node.Tick()
	r.process()
}

// Step delivers a message from a peer.
func (r *Replica) Step(m raft.Message) {
	r.node.Step(m)
	r.process()
}

// Submit starts a client operation; done is called exactly once with the
// result, possibly before Submit returns. If the replica crashes first, done
// is never called and the client must time out.
func (r *Replica) Submit(op Op, done func(Result)) {
	if r.node.Role() != raft.Leader {
		done(Result{Err: ErrWrongLeader, Leader: r.node.Leader()})
		return
	}
	if op.Kind == OpGet {
		r.nextRead++
		id := r.nextRead
		switch err := r.node.ReadIndex(id); err {
		case nil:
			r.reads[id] = waitingRead{key: op.Key, done: done}
		case raft.ErrNotReady:
			done(Result{Err: ErrRetry})
		default:
			done(Result{Err: ErrWrongLeader, Leader: r.node.Leader()})
		}
		r.process()
		return
	}
	data, err := json.Marshal(op)
	if err != nil {
		panic(err)
	}
	index, term, err := r.node.Propose(data)
	if err != nil {
		done(Result{Err: ErrWrongLeader, Leader: r.node.Leader()})
		return
	}
	r.writes[index] = pendingWrite{term: term, op: op, done: done}
	r.process()
}

// process drains Raft's Ready and acts on it.
func (r *Replica) process() {
	for r.node.HasReady() {
		rd := r.node.Ready()
		for _, m := range rd.Messages {
			if r.hooks.OnSend != nil {
				r.hooks.OnSend(m)
			}
			r.tr.Send(m)
		}
		if s := rd.Snapshot; s != nil {
			if err := r.store.Restore(s.Data); err != nil {
				panic(fmt.Sprintf("kv: node %d: bad snapshot: %v", r.id, err))
			}
			r.store.Applied = s.Index
			if r.hooks.OnRestore != nil {
				r.hooks.OnRestore(r.id, *s)
			}
			// Writes at or below the snapshot were committed by someone, but
			// we cannot tell whether it was our entry; let the client retry.
			for _, idx := range sortedKeys(r.writes) {
				if idx <= s.Index {
					w := r.writes[idx]
					delete(r.writes, idx)
					w.done(Result{Err: ErrRetry})
				}
			}
		}
		for _, e := range rd.CommittedEntries {
			r.apply(e)
		}
		for _, rs := range rd.ReadStates {
			if w, ok := r.reads[rs.ID]; ok {
				delete(r.reads, rs.ID)
				w.index = rs.Index
				r.ready = append(r.ready, w)
			}
		}
	}
	r.serveReads()
	r.checkLeadership()
	r.maybeSnapshot()
}

func (r *Replica) apply(e raft.Entry) {
	if r.hooks.OnApply != nil {
		r.hooks.OnApply(r.id, e)
	}
	var res Result
	var op Op
	if e.Data != nil {
		if err := json.Unmarshal(e.Data, &op); err != nil {
			panic(fmt.Sprintf("kv: node %d: bad entry %d: %v", r.id, e.Index, err))
		}
		res = r.store.Apply(e.Index, op)
	} else {
		r.store.Applied = e.Index
	}
	w, ok := r.writes[e.Index]
	if !ok {
		return
	}
	delete(r.writes, e.Index)
	if w.term != e.Term || e.Data == nil || op.ClientID != w.op.ClientID || op.Seq != w.op.Seq {
		// A different leader's entry won this index; ours was lost.
		w.done(Result{Err: ErrRetry})
		return
	}
	w.done(res)
}

func (r *Replica) serveReads() {
	keep := r.ready[:0]
	for _, w := range r.ready {
		if w.index <= r.store.Applied {
			w.done(r.store.Get(w.key))
		} else {
			keep = append(keep, w)
		}
	}
	r.ready = keep
}

// checkLeadership fails every in-flight request when this node loses
// leadership or moves to a new term: their outcome is now unknown, and the
// client must retry (exactly-once dedup makes that safe).
func (r *Replica) checkLeadership() {
	term, role := r.node.Term(), r.node.Role()
	if term == r.lastTerm && role == r.lastRole {
		return
	}
	r.lastTerm, r.lastRole = term, role
	if role == raft.Leader {
		return // a brand-new leader has nothing in flight
	}
	leader := r.node.Leader()
	for _, idx := range sortedKeys(r.writes) {
		w := r.writes[idx]
		delete(r.writes, idx)
		w.done(Result{Err: ErrRetry, Leader: leader})
	}
	for _, id := range sortedKeys(r.reads) {
		w := r.reads[id]
		delete(r.reads, id)
		w.done(Result{Err: ErrWrongLeader, Leader: leader})
	}
	// Reads already in r.ready keep waiting: leadership was confirmed for
	// them, so serving them once w.index is applied is still linearizable.
}

func (r *Replica) maybeSnapshot() {
	if r.every == 0 {
		return
	}
	st := r.node.Status()
	if st.Applied >= st.SnapIndex+r.every && r.store.Applied == st.Applied {
		if err := r.node.Compact(st.Applied, r.store.Snapshot()); err != nil {
			panic(err)
		}
	}
}

// sortedKeys keeps callback order deterministic (Go randomizes map order).
func sortedKeys[V any](m map[uint64]V) []uint64 {
	return slices.Sorted(maps.Keys(m))
}
