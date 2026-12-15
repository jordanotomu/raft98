package raft

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// testNet is a tiny synchronous harness: messages are delivered in FIFO order
// until the network is quiet, links can be cut, and nodes can be crashed and
// restarted from their storage. The randomized, fault-injecting tests live in
// package sim; these tests pin down individual rules.
type testNet struct {
	t        *testing.T
	ids      []int
	nodes    map[int]*Raft
	storage  map[int]*MemoryStorage
	applied  map[int][]Entry
	cut      map[[2]int]bool
	queue    []Message
	sent     []Message // every message ever sent, for assertions
	snapshot map[int]*Snapshot
}

func newTestNet(t *testing.T, n int) *testNet {
	t.Helper()
	tn := &testNet{
		t:        t,
		nodes:    map[int]*Raft{},
		storage:  map[int]*MemoryStorage{},
		applied:  map[int][]Entry{},
		cut:      map[[2]int]bool{},
		snapshot: map[int]*Snapshot{},
	}
	for i := 1; i <= n; i++ {
		tn.ids = append(tn.ids, i)
		tn.storage[i] = NewMemoryStorage()
	}
	for _, id := range tn.ids {
		tn.start(id)
	}
	return tn
}

func (tn *testNet) start(id int) {
	r, err := New(Config{
		ID:            id,
		Peers:         tn.ids,
		ElectionTick:  10,
		HeartbeatTick: 1,
		Storage:       tn.storage[id],
		Rand:          rand.New(rand.NewPCG(uint64(id), 42)),
	})
	if err != nil {
		tn.t.Fatal(err)
	}
	tn.nodes[id] = r
	tn.applied[id] = nil
}

// crash discards a node's volatile state; restart rebuilds it from storage.
func (tn *testNet) crash(id int)   { delete(tn.nodes, id) }
func (tn *testNet) restart(id int) { tn.start(id) }

func (tn *testNet) isolate(id int) {
	for _, p := range tn.ids {
		if p != id {
			tn.cut[[2]int{id, p}] = true
			tn.cut[[2]int{p, id}] = true
		}
	}
}

func (tn *testNet) heal() { tn.cut = map[[2]int]bool{} }

func (tn *testNet) collect() {
	for _, id := range tn.ids {
		r := tn.nodes[id]
		if r == nil {
			continue
		}
		rd := r.Ready()
		if rd.Snapshot != nil {
			tn.snapshot[id] = rd.Snapshot
			tn.applied[id] = nil
		}
		tn.applied[id] = append(tn.applied[id], rd.CommittedEntries...)
		tn.queue = append(tn.queue, rd.Messages...)
		tn.sent = append(tn.sent, rd.Messages...)
	}
}

// settle delivers messages until none are left.
func (tn *testNet) settle() {
	tn.collect()
	for steps := 0; len(tn.queue) > 0; steps++ {
		if steps > 100000 {
			tn.t.Fatal("network did not settle")
		}
		m := tn.queue[0]
		tn.queue = tn.queue[1:]
		if r := tn.nodes[m.To]; r != nil && !tn.cut[[2]int{m.From, m.To}] {
			r.Step(m)
		}
		tn.collect()
	}
}

func (tn *testNet) tick(id int, n int) {
	for range n {
		if r := tn.nodes[id]; r != nil {
			r.Tick()
		}
	}
	tn.settle()
}

func (tn *testNet) tickAll(n int) {
	for range n {
		for _, id := range tn.ids {
			if r := tn.nodes[id]; r != nil {
				r.Tick()
			}
		}
		tn.settle()
	}
}

// elect makes id time out and campaign.
func (tn *testNet) elect(id int) {
	tn.t.Helper()
	r := tn.nodes[id]
	for r.Role() != Candidate && r.Role() != Leader {
		r.Tick()
	}
	tn.settle()
	if r.Role() != Leader {
		tn.t.Fatalf("node %d failed to become leader: %+v", id, r.Status())
	}
}

func (tn *testNet) leaders() []int {
	var ls []int
	for _, id := range tn.ids {
		if r := tn.nodes[id]; r != nil && r.Role() == Leader {
			ls = append(ls, id)
		}
	}
	return ls
}

func (tn *testNet) propose(id int, cmd string) uint64 {
	tn.t.Helper()
	idx, _, err := tn.nodes[id].Propose([]byte(cmd))
	if err != nil {
		tn.t.Fatalf("propose on %d: %v", id, err)
	}
	tn.settle()
	return idx
}

func appliedCmds(es []Entry) []string {
	var out []string
	for _, e := range es {
		if e.Data != nil {
			out = append(out, string(e.Data))
		}
	}
	return out
}

func TestSingleNodeCluster(t *testing.T) {
	tn := newTestNet(t, 1)
	tn.elect(1)
	tn.propose(1, "x")
	if got := appliedCmds(tn.applied[1]); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("applied %v", got)
	}
}

func TestElection(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	if ls := tn.leaders(); !slices.Equal(ls, []int{1}) {
		t.Fatalf("leaders = %v", ls)
	}
	for _, id := range []int{2, 3} {
		st := tn.nodes[id].Status()
		if st.Role != Follower || st.Term != 1 || st.Vote != 1 || st.Leader != 1 {
			t.Errorf("node %d: %+v", id, st)
		}
	}
	// Heartbeats keep followers from timing out.
	tn.tickAll(100)
	if ls := tn.leaders(); !slices.Equal(ls, []int{1}) || tn.nodes[1].Term() != 1 {
		t.Fatalf("leadership changed under heartbeats: leaders=%v term=%d", ls, tn.nodes[1].Term())
	}
}

func TestReelectionAfterLeaderCrash(t *testing.T) {
	tn := newTestNet(t, 5)
	tn.elect(1)
	tn.crash(1)
	tn.tickAll(40)
	ls := tn.leaders()
	if len(ls) != 1 || ls[0] == 1 {
		t.Fatalf("leaders after crash = %v", ls)
	}
	if term := tn.nodes[ls[0]].Term(); term < 2 {
		t.Fatalf("new leader term %d", term)
	}
}

func TestNoLeaderWithoutQuorum(t *testing.T) {
	tn := newTestNet(t, 5)
	tn.crash(3)
	tn.crash(4)
	tn.crash(5)
	tn.tickAll(200)
	if ls := tn.leaders(); len(ls) != 0 {
		t.Fatalf("minority elected %v", ls)
	}
}

// A node grants at most one vote per term, and remembers it across a restart.
func TestOneVotePerTermSurvivesRestart(t *testing.T) {
	tn := newTestNet(t, 3)
	r := tn.nodes[3]
	r.Step(Message{Type: MsgVote, From: 1, To: 3, Term: 5})
	if r.vote != 1 {
		t.Fatalf("vote = %d, want 1", r.vote)
	}
	tn.crash(3)
	tn.restart(3)
	r = tn.nodes[3]
	r.Ready()
	r.Step(Message{Type: MsgVote, From: 2, To: 3, Term: 5})
	rd := r.Ready()
	if len(rd.Messages) != 1 || rd.Messages[0].Granted {
		t.Fatalf("second vote in term 5 granted after restart: %+v", rd.Messages)
	}
	if st := r.Status(); st.Term != 5 || st.Vote != 1 {
		t.Fatalf("restored state %+v", st)
	}
}

// Section 5.4.1: a voter rejects candidates whose log is less up to date.
func TestVoteRequiresUpToDateLog(t *testing.T) {
	cases := []struct {
		name                string
		lastIndex, lastTerm uint64
		candIndex, candTerm uint64
		wantGrant           bool
	}{
		{"higher last term wins even if shorter", 5, 2, 1, 3, true},
		{"lower last term loses even if longer", 5, 2, 9, 1, false},
		{"same term, shorter log loses", 5, 2, 4, 2, false},
		{"same term, equal length wins", 5, 2, 5, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := NewMemoryStorage()
			var es []Entry
			for i := uint64(1); i <= tc.lastIndex; i++ {
				term := uint64(1)
				if i == tc.lastIndex {
					term = tc.lastTerm
				}
				es = append(es, Entry{Index: i, Term: term})
			}
			st.Append(es)
			st.SetHardState(HardState{Term: tc.lastTerm})
			r, err := New(Config{ID: 1, Peers: []int{1, 2}, Storage: st})
			if err != nil {
				t.Fatal(err)
			}
			r.Step(Message{Type: MsgVote, From: 2, To: 1, Term: 10, LastLogIndex: tc.candIndex, LastLogTerm: tc.candTerm})
			rd := r.Ready()
			if got := rd.Messages[0].Granted; got != tc.wantGrant {
				t.Fatalf("granted = %v, want %v", got, tc.wantGrant)
			}
		})
	}
}

func TestReplicationAndCommit(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	for i := range 10 {
		tn.propose(1, fmt.Sprintf("c%d", i))
	}
	tn.tickAll(2) // heartbeats carry the new commit index to followers
	want := appliedCmds(tn.applied[1])
	if len(want) != 10 {
		t.Fatalf("leader applied %v", want)
	}
	for _, id := range []int{2, 3} {
		if got := appliedCmds(tn.applied[id]); !slices.Equal(got, want) {
			t.Errorf("node %d applied %v, want %v", id, got, want)
		}
	}
}

func TestCommitNeedsMajority(t *testing.T) {
	tn := newTestNet(t, 5)
	tn.elect(1)
	base := tn.nodes[1].Status().Commit
	tn.isolate(3)
	tn.isolate(4)
	tn.isolate(5)
	// Only nodes 1 and 2 hold the entry: 2 of 5 is not a majority.
	tn.nodes[1].Propose([]byte("x"))
	tn.settle()
	tn.tick(1, 1)
	if c := tn.nodes[1].Status().Commit; c != base {
		t.Fatalf("committed %d with a minority", c)
	}
	tn.heal()
	tn.tick(1, 1)
	if c := tn.nodes[1].Status().Commit; c != base+1 {
		t.Fatalf("commit = %d after heal, want %d", c, base+1)
	}
}

// Section 5.4.2 / Figure 8: a leader must not commit an entry from an earlier
// term just because it is stored on a majority. Only entries from the current
// term are committed by counting replicas.
func TestCommitOnlyCurrentTermByCounting(t *testing.T) {
	st := NewMemoryStorage()
	st.Append([]Entry{{Index: 1, Term: 1}, {Index: 2, Term: 2}})
	st.SetHardState(HardState{Term: 3})
	r, err := New(Config{ID: 1, Peers: []int{1, 2, 3, 4, 5}, Storage: st})
	if err != nil {
		t.Fatal(err)
	}
	r.becomeCandidate()
	for _, p := range []int{2, 3} {
		r.Step(Message{Type: MsgVoteResp, From: p, To: 1, Term: 4, Granted: true})
	}
	if r.Role() != Leader {
		t.Fatal("not leader")
	}
	r.Ready()
	// Two followers report holding index 2 (from term 2): 3 of 5 have it.
	for _, p := range []int{2, 3} {
		r.Step(Message{Type: MsgAppResp, From: p, To: 1, Term: 4, Success: true, MatchIndex: 2})
	}
	if c := r.Status().Commit; c != 0 {
		t.Fatalf("committed index %d from an earlier term by counting replicas", c)
	}
	// Once the term-4 no-op at index 3 reaches a majority, 1..3 commit together.
	for _, p := range []int{2, 3} {
		r.Step(Message{Type: MsgAppResp, From: p, To: 1, Term: 4, Success: true, MatchIndex: 3})
	}
	if c := r.Status().Commit; c != 3 {
		t.Fatalf("commit = %d, want 3", c)
	}
}

// A follower with a long conflicting suffix is repaired, and the fast
// backtracking hint skips a whole term per round trip instead of one entry.
func TestConflictingSuffixRepairedWithFastBacktrack(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	tn.propose(1, "a")
	// Node 1 keeps writing in term 1 while cut off from everyone.
	tn.isolate(1)
	for i := range 50 {
		tn.nodes[1].Propose([]byte(fmt.Sprintf("stale%d", i)))
	}
	tn.settle()
	// Nodes 2 and 3 elect a new leader and commit different entries.
	tn.cut = map[[2]int]bool{{1, 2}: true, {2, 1}: true, {1, 3}: true, {3, 1}: true}
	tn.elect(2)
	for i := range 5 {
		tn.propose(2, fmt.Sprintf("new%d", i))
	}
	tn.sent = nil
	tn.heal()
	tn.tickAll(3)

	if ls := tn.leaders(); !slices.Equal(ls, []int{2}) {
		t.Fatalf("leaders = %v", ls)
	}
	want := appliedCmds(tn.applied[2])
	if got := appliedCmds(tn.applied[1]); !slices.Equal(got, want) {
		t.Fatalf("node 1 applied %v, want %v", got, want)
	}
	rejects := 0
	for _, m := range tn.sent {
		if m.Type == MsgAppResp && m.From == 1 && !m.Success {
			rejects++
		}
	}
	if rejects > 3 {
		t.Fatalf("%d rejections to repair a 50-entry conflict; fast backtracking should need ~1", rejects)
	}
}

// Figure 2, AppendEntries step 5: a follower may only commit up to the last
// entry this message proved matches the leader, not up to its own last
// index. Entries beyond that point may be a stale suffix from an old term.
func TestFollowerCommitBoundedByVerifiedPrefix(t *testing.T) {
	st := NewMemoryStorage()
	st.Append([]Entry{{Index: 1, Term: 1}, {Index: 2, Term: 1}, {Index: 3, Term: 1, Data: []byte("stale")}})
	st.SetHardState(HardState{Term: 2})
	r, _ := New(Config{ID: 2, Peers: []int{1, 2, 3}, Storage: st})
	r.Step(Message{Type: MsgApp, From: 1, To: 2, Term: 2, PrevLogIndex: 1, PrevLogTerm: 1,
		Entries: []Entry{{Index: 2, Term: 1}}, LeaderCommit: 5})
	if c := r.Status().Commit; c != 2 {
		t.Fatalf("commit = %d, want 2 (index 3 was not verified by this message)", c)
	}
}

// A delayed AppendEntries that arrives after a newer one must not truncate
// entries the follower already acknowledged.
func TestStaleAppendDoesNotTruncate(t *testing.T) {
	st := NewMemoryStorage()
	r, _ := New(Config{ID: 2, Peers: []int{1, 2, 3}, Storage: st})
	newer := Message{Type: MsgApp, From: 1, To: 2, Term: 1, Entries: []Entry{{Index: 1, Term: 1}, {Index: 2, Term: 1}, {Index: 3, Term: 1}}}
	older := Message{Type: MsgApp, From: 1, To: 2, Term: 1, Entries: []Entry{{Index: 1, Term: 1}}}
	r.Step(newer)
	r.Step(older)
	if last := r.Status().LastIndex; last != 3 {
		t.Fatalf("last index = %d after stale append, want 3", last)
	}
}

func TestCrashAndRestartKeepsCommittedLog(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	for i := range 5 {
		tn.propose(1, fmt.Sprintf("c%d", i))
	}
	tn.tickAll(1)
	for _, id := range tn.ids {
		tn.crash(id)
	}
	for _, id := range tn.ids {
		tn.restart(id)
		st := tn.nodes[id].Status()
		if st.LastIndex != 6 || st.Term != 1 {
			t.Fatalf("node %d after restart: %+v", id, st)
		}
	}
	tn.tickAll(40)
	ls := tn.leaders()
	if len(ls) != 1 {
		t.Fatalf("leaders = %v", ls)
	}
	tn.propose(ls[0], "after")
	tn.tickAll(1)
	for _, id := range tn.ids {
		got := appliedCmds(tn.applied[id])
		want := []string{"c0", "c1", "c2", "c3", "c4", "after"}
		if !slices.Equal(got, want) {
			t.Errorf("node %d re-applied %v, want %v", id, got, want)
		}
	}
}

func TestSnapshotCatchUp(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	tn.isolate(3)
	for i := range 20 {
		tn.propose(1, fmt.Sprintf("c%d", i))
	}
	tn.tickAll(1)
	// Leader compacts everything it has applied.
	applied := tn.nodes[1].Status().Applied
	if err := tn.nodes[1].Compact(applied, []byte("image")); err != nil {
		t.Fatal(err)
	}
	if st := tn.nodes[1].Status(); st.SnapIndex != applied || st.LastIndex != applied {
		t.Fatalf("after compact: %+v", st)
	}
	tn.heal()
	tn.sent = nil
	tn.propose(1, "tail")
	tn.tickAll(2)

	sawSnap := slices.ContainsFunc(tn.sent, func(m Message) bool { return m.Type == MsgSnap && m.To == 3 })
	if !sawSnap {
		t.Fatal("leader did not send InstallSnapshot to the lagging follower")
	}
	if s := tn.snapshot[3]; s == nil || string(s.Data) != "image" || s.Index != applied {
		t.Fatalf("follower snapshot = %+v", s)
	}
	if got := appliedCmds(tn.applied[3]); !slices.Equal(got, []string{"tail"}) {
		t.Fatalf("follower applied after snapshot %v", got)
	}
	// The follower persisted the snapshot and restores it on restart.
	tn.crash(3)
	tn.restart(3)
	rd := tn.nodes[3].Ready()
	if rd.Snapshot == nil || rd.Snapshot.Index != applied {
		t.Fatalf("restart did not restore snapshot: %+v", rd.Snapshot)
	}
}

func TestCompactAheadOfAppliedFails(t *testing.T) {
	tn := newTestNet(t, 1)
	tn.elect(1)
	r := tn.nodes[1]
	r.Propose([]byte("x")) // not yet drained through Ready, so not applied
	if err := r.Compact(r.Status().LastIndex, nil); err != ErrCompactAhead {
		t.Fatalf("err = %v", err)
	}
}

func TestReadIndexNeedsQuorumAck(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	r := tn.nodes[1]

	if err := r.ReadIndex(7); err != nil {
		t.Fatal(err)
	}
	var states []ReadState
	collect := func() {
		for _, id := range tn.ids {
			if n := tn.nodes[id]; n != nil {
				rd := n.Ready()
				tn.queue = append(tn.queue, rd.Messages...)
				if id == 1 {
					states = append(states, rd.ReadStates...)
				}
			}
		}
	}
	collect()
	for len(tn.queue) > 0 {
		m := tn.queue[0]
		tn.queue = tn.queue[1:]
		tn.nodes[m.To].Step(m)
		collect()
	}
	if len(states) != 1 || states[0].ID != 7 || states[0].Index != r.Status().Commit {
		t.Fatalf("read states = %+v", states)
	}

	// An isolated leader cannot confirm leadership, so the read never
	// completes (the client times out and retries elsewhere).
	tn.isolate(1)
	states = nil
	r.ReadIndex(8)
	collect()
	tn.queue = nil
	if len(states) != 0 {
		t.Fatalf("isolated leader served a read: %+v", states)
	}
}

func TestReadIndexRejectedBeforeNoopCommits(t *testing.T) {
	tn := newTestNet(t, 3)
	r := tn.nodes[1]
	for r.Role() != Candidate {
		r.Tick()
	}
	for _, p := range []int{2, 3} {
		r.Step(Message{Type: MsgVoteResp, From: p, To: 1, Term: r.Term(), Granted: true})
	}
	if r.Role() != Leader {
		t.Fatal("not leader")
	}
	if err := r.ReadIndex(1); err != ErrNotReady {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
}

func TestCheckQuorumStepsDown(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	tn.isolate(1)
	tn.tick(1, 25)
	if tn.nodes[1].Role() == Leader {
		t.Fatal("isolated leader did not step down")
	}
}

func TestProposeOnFollowerFails(t *testing.T) {
	tn := newTestNet(t, 3)
	tn.elect(1)
	if _, _, err := tn.nodes[2].Propose([]byte("x")); err != ErrNotLeader {
		t.Fatalf("err = %v", err)
	}
}

// Only a vote granted or an AppendEntries from the leader restarts the
// election timer (Figure 2). Merely learning of a newer term must not, or a
// candidate that can never win keeps everyone else from standing.
func TestNewerTermAloneDoesNotResetElectionTimer(t *testing.T) {
	for _, m := range []Message{
		{Type: MsgVote, From: 2, To: 1, Term: 9}, // refused: its log is behind ours
		{Type: MsgVoteResp, From: 2, To: 1, Term: 9},
		{Type: MsgAppResp, From: 2, To: 1, Term: 9},
	} {
		tn := newTestNet(t, 3)
		tn.elect(3)
		tn.propose(3, "x")
		r := tn.nodes[1]
		for range 5 {
			r.Tick()
		}
		before := r.Status().ElectionElapsed
		r.Step(m)
		st := r.Status()
		if st.Term != 9 || st.Vote != None {
			t.Fatalf("%v: term %d vote %d", m.Type, st.Term, st.Vote)
		}
		if before == 0 || st.ElectionElapsed != before {
			t.Errorf("%v: election timer went from %d to %d", m.Type, before, st.ElectionElapsed)
		}
	}
}

// A vote from a node outside the configuration must not count.
func TestMessagesFromNonMembersIgnored(t *testing.T) {
	tn := newTestNet(t, 3)
	r := tn.nodes[1]
	for r.Role() != Candidate {
		r.Tick()
	}
	r.Step(Message{Type: MsgVoteResp, From: 4, To: 1, Term: r.Term(), Granted: true})
	if r.Role() != Candidate {
		t.Fatal("elected by a node that is not in the cluster")
	}
	r.Step(Message{Type: MsgVote, From: 4, To: 1, Term: 50})
	if r.Term() == 50 {
		t.Fatal("a non-member bumped the term")
	}
	if got := r.Votes(); !slices.Equal(got, []int{1}) {
		t.Fatalf("votes = %v", got)
	}
	r.Step(Message{Type: MsgVoteResp, From: 2, To: 1, Term: r.Term(), Granted: true})
	if r.Role() != Leader || len(r.Progress()) != 2 {
		t.Fatalf("role %v, progress %+v", r.Role(), r.Progress())
	}
}
