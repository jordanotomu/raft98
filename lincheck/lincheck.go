// Package lincheck checks whether a concurrent history of operations is
// linearizable with respect to a sequential model.
//
// It implements the Wing & Gong search with the two improvements popularized
// by Lowe and by Porcupine: the history is kept as a doubly linked list of
// call and return events so "lifting" a linearized operation out of it is
// O(1), and a cache of (set of linearized operations, model state) pairs
// prunes configurations that have already been explored. Histories can also
// be split into independent partitions (for a key-value store, one per key)
// that are checked separately, which turns an exponential search over the
// whole history into many small ones.
package lincheck

import (
	"slices"
	"sort"
)

// Operation is one completed client operation: its input, the output the
// client observed, and the interval [Call, Return] during which it was in
// flight. Times only need to be comparable, not wall-clock.
type Operation[I, O any] struct {
	Client int
	Input  I
	Output O
	Call   int64
	Return int64
}

// Model is a sequential specification.
type Model[S comparable, I, O any] struct {
	// Init returns the initial state.
	Init func() S
	// Step applies input to state. It reports whether the operation could
	// have produced output in that state, and the resulting state.
	Step func(state S, input I, output O) (ok bool, next S)
	// Partition optionally splits a history into independent sub-histories.
	Partition func(ops []Operation[I, O]) [][]Operation[I, O]
}

// Verdict is the outcome of a check.
type Verdict int

// Possible verdicts.
const (
	Ok      Verdict = iota // linearizable
	Illegal                // provably not linearizable
	Unknown                // search budget exhausted
)

func (v Verdict) String() string {
	return [...]string{"linearizable", "NOT linearizable", "unknown (budget exhausted)"}[v]
}

// Result describes a check.
type Result[I, O any] struct {
	Verdict Verdict
	// Partitions is the number of independent sub-histories checked.
	Partitions int
	// Failed is the smallest sub-history that is not linearizable, for
	// debugging.
	Failed []Operation[I, O]
	// Steps is the number of search steps taken.
	Steps int
}

// Check decides whether history is linearizable under model. budget bounds
// the search steps per partition (0 means no limit).
func Check[S comparable, I, O any](model Model[S, I, O], history []Operation[I, O], budget int) Result[I, O] {
	parts := [][]Operation[I, O]{history}
	if model.Partition != nil {
		parts = model.Partition(history)
	}
	res := Result[I, O]{Verdict: Ok, Partitions: len(parts)}
	// Check small partitions first so a failure is reported on the
	// smallest counterexample.
	sort.SliceStable(parts, func(i, j int) bool { return len(parts[i]) < len(parts[j]) })
	for _, p := range parts {
		v, steps := checkPartition(model, p, budget)
		res.Steps += steps
		switch v {
		case Illegal:
			res.Verdict = Illegal
			res.Failed = p
			return res
		case Unknown:
			res.Verdict = Unknown
		}
	}
	return res
}

type node struct {
	op         int
	call       bool
	match      *node // a call's matching return
	prev, next *node
}

func lift(e *node) {
	e.prev.next = e.next
	if e.next != nil {
		e.next.prev = e.prev
	}
	m := e.match
	m.prev.next = m.next
	if m.next != nil {
		m.next.prev = m.prev
	}
}

func unlift(e *node) {
	m := e.match
	m.prev.next = m
	if m.next != nil {
		m.next.prev = m
	}
	e.prev.next = e
	if e.next != nil {
		e.next.prev = e
	}
}

type bitset []uint64

func (b bitset) set(i int)           { b[i/64] |= 1 << (i % 64) }
func (b bitset) clear(i int)         { b[i/64] &^= 1 << (i % 64) }
func (b bitset) equal(o bitset) bool { return slices.Equal(b, o) }
func (b bitset) hash() uint64 {
	h := uint64(14695981039346656037)
	for _, w := range b {
		h ^= w
		h *= 1099511628211
	}
	return h
}

type cacheEntry[S comparable] struct {
	lin   bitset
	state S
}

func checkPartition[S comparable, I, O any](model Model[S, I, O], ops []Operation[I, O], budget int) (Verdict, int) {
	n := len(ops)
	if n == 0 {
		return Ok, 0
	}
	type ev struct {
		t    int64
		ret  bool
		op   int
		node *node
	}
	evs := make([]ev, 0, 2*n)
	for i, o := range ops {
		evs = append(evs, ev{t: o.Call, op: i}, ev{t: o.Return, ret: true, op: i})
	}
	// On equal timestamps put calls first: the operations are then treated
	// as overlapping, which is the conservative (permissive) reading.
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].t != evs[j].t {
			return evs[i].t < evs[j].t
		}
		return !evs[i].ret && evs[j].ret
	})
	head := &node{}
	prev := head
	calls := make([]*node, n)
	for i := range evs {
		nd := &node{op: evs[i].op, call: !evs[i].ret, prev: prev}
		prev.next = nd
		prev = nd
		if nd.call {
			calls[nd.op] = nd
		} else {
			calls[nd.op].match = nd
		}
	}

	type frame struct {
		n     *node
		state S
	}
	lin := make(bitset, (n+63)/64)
	cache := map[uint64][]cacheEntry[S]{}
	var stack []frame
	state := model.Init()
	entry := head.next
	steps := 0
	for head.next != nil {
		steps++
		if budget > 0 && steps > budget {
			return Unknown, steps
		}
		if entry.call {
			o := ops[entry.op]
			if ok, next := model.Step(state, o.Input, o.Output); ok {
				lin.set(entry.op)
				h := lin.hash()
				seen := slices.ContainsFunc(cache[h], func(c cacheEntry[S]) bool {
					return c.state == next && c.lin.equal(lin)
				})
				if !seen {
					cache[h] = append(cache[h], cacheEntry[S]{lin: slices.Clone(lin), state: next})
					stack = append(stack, frame{n: entry, state: state})
					state = next
					lift(entry)
					entry = head.next
					continue
				}
				lin.clear(entry.op)
			}
			entry = entry.next
			continue
		}
		// Reached the return of an operation we could not linearize before
		// it completed: backtrack.
		if len(stack) == 0 {
			return Illegal, steps
		}
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		state = f.state
		lin.clear(f.n.op)
		unlift(f.n)
		entry = f.n.next
	}
	return Ok, steps
}
