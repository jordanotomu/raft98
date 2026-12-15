package sim

import (
	"bytes"
	"fmt"
	"hash/fnv"

	"github.com/jordanotomu/raft98/raft"
)

// Checker verifies Raft's safety properties (Figure 3 of the paper) while a
// simulation runs. It sees every node after every event, so a violation is
// caught at the step where it happens, not just in the final state.
//
//   - Election Safety: at most one leader per term.
//   - Leader Append-Only: a leader never overwrites or deletes entries in its
//     own log.
//   - Log Matching: if two logs hold an entry with the same index and term,
//     the logs are identical up to that index.
//   - Leader Completeness: an entry committed in term T is present in the log
//     of every leader of a term greater than T.
//   - State Machine Safety: no two nodes apply different entries at the same
//     index (checked on every apply, and on every snapshot restore).
//
// It also checks a few implementation invariants that the proofs lean on:
// commit indexes never move backwards, and each node applies entries in
// order without gaps.
type Checker struct {
	leaders     map[uint64]int       // term -> leader
	committed   map[uint64]commitRec // index -> first observation
	applied     map[uint64]applyRec  // index -> what was applied there
	snapDigests map[uint64]uint64    // snapshot index -> digest of its data
	lastCommit  map[int]uint64       // node -> commit index, this incarnation
	lastApplied map[int]uint64       // node -> applied index, this incarnation
	leading     map[int]leaderTail   // node -> end of its log when last seen leading
	observed    int                  // observations since last log check
	Counts      CheckCounts          // how much checking was done
	Violations  []string
}

// CheckCounts tallies the checks a run performed, for reporting.
type CheckCounts struct {
	Observations     int // node states inspected
	LeadersChecked   int // new leaders checked for completeness
	EntriesApplied   int // applies checked for state machine safety
	LogMatchingScans int // full pairwise log comparisons
}

type leaderTail struct{ term, lastIndex, lastTerm uint64 }

type commitRec struct {
	term       uint64 // term of the committed entry
	commitTerm uint64 // term of the node that first reported it committed
}

type applyRec struct {
	term   uint64
	digest uint64
}

func newChecker() *Checker {
	return &Checker{
		leaders:     map[uint64]int{},
		committed:   map[uint64]commitRec{},
		applied:     map[uint64]applyRec{},
		snapDigests: map[uint64]uint64{},
		lastCommit:  map[int]uint64{},
		lastApplied: map[int]uint64{},
		leading:     map[int]leaderTail{},
	}
}

// OK reports whether no violation has been found.
func (k *Checker) OK() bool { return len(k.Violations) == 0 }

func (k *Checker) fail(format string, args ...any) {
	if len(k.Violations) < 20 {
		k.Violations = append(k.Violations, fmt.Sprintf(format, args...))
	}
}

func digest(b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	if b == nil {
		h.Write([]byte{0xff}) // distinguish no-op from empty command
	}
	return h.Sum64()
}

func (k *Checker) onBoot(n *Node) {
	k.lastCommit[n.ID] = 0
	k.lastApplied[n.ID] = 0
	delete(k.leading, n.ID)
}

func (k *Checker) onApply(id int, e raft.Entry) {
	k.Counts.EntriesApplied++
	if want := k.lastApplied[id] + 1; e.Index != want {
		k.fail("node %d applied index %d, expected %d (gap or repeat)", id, e.Index, want)
	}
	k.lastApplied[id] = e.Index
	d := digest(e.Data)
	if prev, ok := k.applied[e.Index]; ok {
		if prev.term != e.Term || prev.digest != d {
			k.fail("STATE MACHINE SAFETY: node %d applied term-%d entry at index %d, another node applied term-%d",
				id, e.Term, e.Index, prev.term)
		}
		return
	}
	k.applied[e.Index] = applyRec{term: e.Term, digest: d}
}

func (k *Checker) onRestore(id int, s raft.Snapshot) {
	k.lastApplied[id] = s.Index
	if rec, ok := k.committed[s.Index]; ok && rec.term != s.Term {
		k.fail("STATE MACHINE SAFETY: node %d restored snapshot at %d with term %d, committed term is %d",
			id, s.Index, s.Term, rec.term)
	}
	if rec, ok := k.applied[s.Index]; ok && rec.term != s.Term {
		k.fail("STATE MACHINE SAFETY: node %d restored snapshot at %d with term %d, applied term is %d",
			id, s.Index, s.Term, rec.term)
	}
	d := digest(s.Data)
	if prev, ok := k.snapDigests[s.Index]; ok && prev != d {
		k.fail("STATE MACHINE SAFETY: two snapshots at index %d have different contents", s.Index)
	}
	k.snapDigests[s.Index] = d
}

func (k *Checker) observe(c *Cluster, n *Node, st raft.Status) {
	k.Counts.Observations++
	r := n.Replica.Raft()

	if st.Role == raft.Leader {
		if prev, ok := k.leaders[st.Term]; ok && prev != n.ID {
			k.fail("ELECTION SAFETY: nodes %d and %d are both leader in term %d", prev, n.ID, st.Term)
		} else if !ok {
			k.leaders[st.Term] = n.ID
			k.checkLeaderCompleteness(n.ID, r, st)
		}
		if was, ok := k.leading[n.ID]; ok && was.term == st.Term && was.lastIndex > st.SnapIndex {
			if t, ok := r.EntryTerm(was.lastIndex); !ok || t != was.lastTerm {
				k.fail("LEADER APPEND-ONLY: leader %d of term %d changed its own entry %d", n.ID, st.Term, was.lastIndex)
			}
		}
		k.leading[n.ID] = leaderTail{st.Term, st.LastIndex, st.LastTerm}
	}

	if st.Commit < k.lastCommit[n.ID] {
		k.fail("node %d commit index went backwards: %d -> %d", n.ID, k.lastCommit[n.ID], st.Commit)
	}
	for i := max(k.lastCommit[n.ID]+1, st.SnapIndex+1); i <= st.Commit; i++ {
		t, ok := r.EntryTerm(i)
		if !ok {
			k.fail("node %d has commit index %d but no entry %d", n.ID, st.Commit, i)
			break
		}
		if rec, seen := k.committed[i]; seen {
			if rec.term != t {
				k.fail("STATE MACHINE SAFETY: index %d committed with term %d on node %d, term %d elsewhere",
					i, t, n.ID, rec.term)
			}
		} else {
			k.committed[i] = commitRec{term: t, commitTerm: st.Term}
		}
	}
	k.lastCommit[n.ID] = max(k.lastCommit[n.ID], st.Commit)

	k.observed++
	if k.observed >= 250 {
		k.observed = 0
		k.CheckLogMatching(c)
	}
}

// checkLeaderCompleteness verifies that a new leader of term T holds every
// entry known to have been committed in an earlier term. The recorded commit
// term is the term of the first node seen treating the entry as committed;
// that is never earlier than the term in which it was actually committed, so
// the check never reports a false violation.
func (k *Checker) checkLeaderCompleteness(id int, r *raft.Raft, st raft.Status) {
	k.Counts.LeadersChecked++
	for i, rec := range k.committed {
		if rec.commitTerm >= st.Term || i <= st.SnapIndex {
			continue // committed later, or covered by the leader's snapshot
		}
		if t, ok := r.EntryTerm(i); !ok || t != rec.term {
			k.fail("LEADER COMPLETENESS: leader %d of term %d is missing committed entry %d (term %d), has term %d",
				id, st.Term, i, rec.term, t)
			return
		}
	}
}

// CheckLogMatching compares every pair of running nodes' logs. For each pair
// it finds the highest index where both hold an entry with the same term and
// requires the logs to be identical (term and payload) at and below it.
func (k *Checker) CheckLogMatching(c *Cluster) {
	k.Counts.LogMatchingScans++
	nodes := c.Nodes()
	for a := 0; a < len(nodes); a++ {
		for b := a + 1; b < len(nodes); b++ {
			if !nodes[a].Up() || !nodes[b].Up() {
				continue
			}
			ra, rb := nodes[a].Replica.Raft(), nodes[b].Replica.Raft()
			sa, sb := ra.Status(), rb.Status()
			lo := max(sa.SnapIndex, sb.SnapIndex) + 1
			hi := min(sa.LastIndex, sb.LastIndex)
			if lo > hi {
				continue
			}
			ea, eb := ra.Entries(lo, hi+1), rb.Entries(lo, hi+1)
			top := -1
			for i := len(ea) - 1; i >= 0; i-- {
				if ea[i].Term == eb[i].Term {
					top = i
					break
				}
			}
			for i := 0; i <= top; i++ {
				if ea[i].Term != eb[i].Term || !bytes.Equal(ea[i].Data, eb[i].Data) || (ea[i].Data == nil) != (eb[i].Data == nil) {
					k.fail("LOG MATCHING: nodes %d and %d agree at index %d (term %d) but differ at index %d",
						nodes[a].ID, nodes[b].ID, ea[top].Index, ea[top].Term, ea[i].Index)
					break
				}
			}
		}
	}
}
