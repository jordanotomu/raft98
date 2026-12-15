package raft

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
)

// Errors returned by Raft.
var (
	ErrNotLeader    = errors.New("raft: not the leader")
	ErrNotReady     = errors.New("raft: leader has not committed an entry in its term yet")
	ErrCompactAhead = errors.New("raft: cannot compact past the applied index")
	ErrEmptyCommand = errors.New("raft: empty command (nil Data is reserved for no-ops)")
)

// Config configures a Raft node.
type Config struct {
	// ID of this node. Must be > 0 and appear in Peers.
	ID int
	// Peers lists every member of the cluster, including ID.
	Peers []int
	// ElectionTick is the base election timeout in ticks. Each follower or
	// candidate picks a fresh random timeout in [ElectionTick, 2*ElectionTick)
	// whenever its timer resets. A leader also uses ElectionTick as its
	// check-quorum interval. Default 10.
	ElectionTick int
	// HeartbeatTick is how many ticks a leader waits between AppendEntries
	// rounds. Must be well below ElectionTick. Default 1.
	HeartbeatTick int
	// MaxEntriesPerMsg caps the entries in one AppendEntries. Default 64.
	MaxEntriesPerMsg int
	// Storage holds durable state. Required.
	Storage Storage
	// Rand drives election-timeout randomization. Supplying a seeded source
	// makes the node fully deterministic. Defaults to a source seeded by ID.
	Rand *rand.Rand
}

type progress struct {
	next, match  uint64 // nextIndex and matchIndex from Figure 2
	readAck      uint64 // highest ReadSeq this peer has acknowledged
	recentActive bool   // heard from this peer since the last quorum check
}

type pendingRead struct {
	id    uint64
	index uint64
	seq   uint64
}

// Raft is a single Raft node's state machine. It is not safe for concurrent
// use; drivers serialize calls to Tick, Step, Propose, ReadIndex, Compact and
// Ready.
type Raft struct {
	id            int
	peers         []int // sorted, includes id
	electionTick  int
	heartbeatTick int
	maxEntries    int
	storage       Storage
	rng           *rand.Rand

	// Persistent state (Figure 2), mirrored in storage.
	term uint64
	vote int
	log  raftLog
	snap *Snapshot // latest snapshot, sent to followers that fall behind it

	// Volatile state.
	role    Role
	leader  int
	commit  uint64
	applied uint64 // highest index handed to the driver via Ready

	// Candidate state.
	votes map[int]bool

	// Leader state.
	prs          map[int]*progress
	readSeq      uint64
	pendingReads []pendingRead

	electionElapsed  int
	heartbeatElapsed int
	electionTimeout  int // randomized

	// Output buffered until the next Ready.
	msgs        []Message
	readStates  []ReadState
	snapToApply *Snapshot
}

// New creates a Raft node, restoring any state found in cfg.Storage.
func New(cfg Config) (*Raft, error) {
	if cfg.ID <= 0 {
		return nil, fmt.Errorf("raft: invalid node id %d", cfg.ID)
	}
	if !slices.Contains(cfg.Peers, cfg.ID) {
		return nil, fmt.Errorf("raft: node %d is not in peers %v", cfg.ID, cfg.Peers)
	}
	if cfg.Storage == nil {
		return nil, errors.New("raft: Storage is required")
	}
	if cfg.ElectionTick == 0 {
		cfg.ElectionTick = 10
	}
	if cfg.HeartbeatTick == 0 {
		cfg.HeartbeatTick = 1
	}
	if cfg.HeartbeatTick >= cfg.ElectionTick {
		return nil, fmt.Errorf("raft: HeartbeatTick (%d) must be less than ElectionTick (%d)", cfg.HeartbeatTick, cfg.ElectionTick)
	}
	if cfg.MaxEntriesPerMsg == 0 {
		cfg.MaxEntriesPerMsg = 64
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.New(rand.NewPCG(uint64(cfg.ID), 0x9e3779b97f4a7c15))
	}
	peers := slices.Clone(cfg.Peers)
	slices.Sort(peers)
	peers = slices.Compact(peers)

	st, err := cfg.Storage.Load()
	if err != nil {
		return nil, fmt.Errorf("raft: load storage: %w", err)
	}
	r := &Raft{
		id:            cfg.ID,
		peers:         peers,
		electionTick:  cfg.ElectionTick,
		heartbeatTick: cfg.HeartbeatTick,
		maxEntries:    cfg.MaxEntriesPerMsg,
		storage:       cfg.Storage,
		rng:           cfg.Rand,
		term:          st.HardState.Term,
		vote:          st.HardState.Vote,
		log: raftLog{
			snapIndex: st.Snapshot.Index,
			snapTerm:  st.Snapshot.Term,
		},
	}
	for _, e := range st.Entries {
		if e.Index <= r.log.snapIndex {
			continue
		}
		r.log.append(e)
	}
	if st.Snapshot.Index > 0 {
		s := st.Snapshot
		r.snap = &s
		// The snapshot holds committed state; hand it to the state machine
		// through the first Ready.
		r.commit, r.applied = s.Index, s.Index
		r.snapToApply = &s
	}
	r.becomeFollower(r.term, None)
	return r, nil
}

// ID returns the node's ID.
func (r *Raft) ID() int { return r.id }

// Role returns the node's current role.
func (r *Raft) Role() Role { return r.role }

// Term returns the node's current term.
func (r *Raft) Term() uint64 { return r.term }

// Leader returns the ID of the leader this node currently follows, or None.
func (r *Raft) Leader() int { return r.leader }

// Status returns a snapshot of the node's state.
func (r *Raft) Status() Status {
	return Status{
		ID:        r.id,
		Role:      r.role,
		RoleName:  r.role.String(),
		Term:      r.term,
		Vote:      r.vote,
		Leader:    r.leader,
		Commit:    r.commit,
		Applied:   r.applied,
		LastIndex: r.log.lastIndex(),
		LastTerm:  r.log.lastTerm(),
		SnapIndex: r.log.snapIndex,
		SnapTerm:  r.log.snapTerm,

		ElectionElapsed: r.electionElapsed,
		ElectionTimeout: r.electionTimeout,
	}
}

// Votes returns the peers that have granted this candidate their vote in the
// current term, itself included, in ID order. For a leader these are the votes
// that elected it. It is empty for a follower.
func (r *Raft) Votes() []int {
	var out []int
	for _, p := range r.peers {
		if r.votes[p] {
			out = append(out, p)
		}
	}
	return out
}

// Progress returns the leader's view of every other peer, in ID order. It is
// empty unless the node is the leader.
func (r *Raft) Progress() []PeerProgress {
	var out []PeerProgress
	for _, p := range r.peers {
		if pr := r.prs[p]; pr != nil && p != r.id {
			out = append(out, PeerProgress{ID: p, Next: pr.next, Match: pr.match, Active: pr.recentActive})
		}
	}
	return out
}

// EntryTerm returns the term of the entry at index i, if it is still in the
// log (or is the snapshot boundary).
func (r *Raft) EntryTerm(i uint64) (uint64, bool) { return r.log.term(i) }

// Entries returns a copy of the log entries in [lo, hi), clamped to the part
// of the log that has not been compacted.
func (r *Raft) Entries(lo, hi uint64) []Entry {
	lo = max(lo, r.log.snapIndex+1)
	hi = min(hi, r.log.lastIndex()+1)
	return r.log.slice(lo, hi)
}

func (r *Raft) quorum() int { return len(r.peers)/2 + 1 }

// ---------------------------------------------------------------------------
// Role transitions

func (r *Raft) resetElectionTimer() {
	r.electionElapsed = 0
	r.electionTimeout = r.electionTick + r.rng.IntN(r.electionTick)
}

func (r *Raft) becomeFollower(term uint64, leader int) {
	if term > r.term {
		r.term, r.vote = term, None
		r.persistHardState()
	}
	r.role = Follower
	r.leader = leader
	r.votes = nil
	r.prs = nil
	r.pendingReads = nil
	r.resetElectionTimer()
}

func (r *Raft) becomeCandidate() {
	r.term++
	r.vote = r.id
	r.persistHardState()
	r.role = Candidate
	r.leader = None
	r.prs = nil
	r.pendingReads = nil
	r.votes = map[int]bool{r.id: true}
	r.resetElectionTimer()
	if r.quorum() == 1 {
		r.becomeLeader()
		return
	}
	for _, p := range r.peers {
		if p == r.id {
			continue
		}
		r.send(Message{
			Type:         MsgVote,
			To:           p,
			LastLogIndex: r.log.lastIndex(),
			LastLogTerm:  r.log.lastTerm(),
		})
	}
}

func (r *Raft) becomeLeader() {
	r.role = Leader
	r.leader = r.id
	r.heartbeatElapsed = 0
	r.electionElapsed = 0
	r.prs = make(map[int]*progress, len(r.peers))
	for _, p := range r.peers {
		r.prs[p] = &progress{next: r.log.lastIndex() + 1}
	}
	// A no-op entry from the new term lets the leader commit entries left
	// over from earlier terms (section 5.4.2) and learn the commit index it
	// needs before serving reads (section 8).
	r.appendEntry(Entry{Term: r.term, Index: r.log.lastIndex() + 1})
	r.broadcastAppend()
}

// ---------------------------------------------------------------------------
// Time

// Tick advances the node's logical clock by one tick.
func (r *Raft) Tick() {
	if r.role == Leader {
		r.heartbeatElapsed++
		r.electionElapsed++
		if r.electionElapsed >= r.electionTick {
			r.electionElapsed = 0
			if !r.checkQuorum() {
				// Partitioned away from a majority: stop accepting writes
				// and reads so clients go find the real leader.
				r.becomeFollower(r.term, None)
				return
			}
		}
		if r.heartbeatElapsed >= r.heartbeatTick {
			r.heartbeatElapsed = 0
			r.broadcastAppend()
		}
		return
	}
	r.electionElapsed++
	if r.electionElapsed >= r.electionTimeout {
		r.becomeCandidate()
	}
}

// checkQuorum reports whether a majority (counting the leader) has responded
// since the last check, and resets the activity flags.
func (r *Raft) checkQuorum() bool {
	active := 0
	for _, p := range r.peers {
		pr := r.prs[p]
		if p == r.id || pr.recentActive {
			active++
		}
		pr.recentActive = false
	}
	return active >= r.quorum()
}

// ---------------------------------------------------------------------------
// Client-facing operations

// Propose appends a command to the leader's log and starts replicating it.
// It returns the index and term the entry was assigned; the command is
// committed if and only if an entry with that index and term is later
// returned in Ready.CommittedEntries.
func (r *Raft) Propose(data []byte) (index, term uint64, err error) {
	if r.role != Leader {
		return 0, 0, ErrNotLeader
	}
	if len(data) == 0 {
		return 0, 0, ErrEmptyCommand
	}
	e := Entry{Term: r.term, Index: r.log.lastIndex() + 1, Data: data}
	r.appendEntry(e)
	r.broadcastAppend()
	return e.Index, e.Term, nil
}

// ReadIndex starts a linearizable read using the ReadIndex protocol (paper
// section 8, Ongaro's thesis section 6.4). The leader records its current
// commit index, then confirms it is still leader by collecting heartbeat
// acknowledgements from a majority. When confirmed, a ReadState with the
// given id is returned in Ready; the read may be served once the state
// machine has applied that index.
func (r *Raft) ReadIndex(id uint64) error {
	if r.role != Leader {
		return ErrNotLeader
	}
	if t, _ := r.log.term(r.commit); t != r.term {
		return ErrNotReady
	}
	if r.quorum() == 1 {
		r.readStates = append(r.readStates, ReadState{Index: r.commit, ID: id})
		return nil
	}
	r.readSeq++
	r.pendingReads = append(r.pendingReads, pendingRead{id: id, index: r.commit, seq: r.readSeq})
	r.broadcastAppend()
	return nil
}

// Compact replaces the log up to and including index with a snapshot whose
// state machine image is data. index must not exceed the applied index.
func (r *Raft) Compact(index uint64, data []byte) error {
	if index <= r.log.snapIndex {
		return nil
	}
	if index > r.applied {
		return ErrCompactAhead
	}
	t, _ := r.log.term(index)
	s := &Snapshot{Index: index, Term: t, Data: data}
	r.log.compact(index, t)
	r.snap = s
	r.must(r.storage.SetSnapshot(*s, r.log.entries))
	return nil
}

// HasReady reports whether Ready would return anything.
func (r *Raft) HasReady() bool {
	return len(r.msgs) > 0 || r.snapToApply != nil || r.applied < r.commit || len(r.readStates) > 0
}

// Ready drains and returns the work accumulated since the last call. The
// caller must process it before calling Ready again; entries returned are
// considered applied.
func (r *Raft) Ready() Ready {
	rd := Ready{Messages: r.msgs, ReadStates: r.readStates, Snapshot: r.snapToApply}
	r.msgs, r.readStates, r.snapToApply = nil, nil, nil
	if r.applied < r.commit {
		rd.CommittedEntries = r.log.slice(r.applied+1, r.commit+1)
		r.applied = r.commit
	}
	return rd
}

// ---------------------------------------------------------------------------
// Message handling

// Step processes a message received from a peer.
func (r *Raft) Step(m Message) {
	if m.To != r.id || m.From == r.id || !slices.Contains(r.peers, m.From) {
		return // misrouted, or from outside the cluster: must not count toward a quorum
	}
	switch {
	case m.Term > r.term:
		leader := None
		if m.Type == MsgApp || m.Type == MsgSnap {
			leader = m.From
		}
		elapsed, wasFollower := r.electionElapsed, r.role == Follower
		r.becomeFollower(m.Term, leader)
		if leader == None && wasFollower {
			// Figure 2: only AppendEntries from the leader or granting a
			// vote resets the election timer. A disruptive candidate with
			// a stale log, or a late reply from a newer term, must not
			// keep this node from timing out.
			r.electionElapsed = elapsed
		}
	case m.Term < r.term:
		// A stale sender. Reply to requests so it learns the new term and
		// steps down; drop stale responses.
		switch m.Type {
		case MsgVote:
			r.send(Message{Type: MsgVoteResp, To: m.From})
		case MsgApp, MsgSnap:
			r.send(Message{Type: MsgAppResp, To: m.From, RejectIndex: m.PrevLogIndex})
		}
		return
	}

	switch m.Type {
	case MsgVote:
		r.handleVote(m)
	case MsgVoteResp:
		r.handleVoteResp(m)
	case MsgApp, MsgSnap:
		if r.role == Leader {
			// Election Safety makes this impossible; ignore rather than
			// corrupt state if a buggy peer sends it.
			return
		}
		if r.role == Candidate {
			r.becomeFollower(r.term, m.From)
		}
		r.leader = m.From
		r.resetElectionTimer()
		if m.Type == MsgApp {
			r.handleAppend(m)
		} else {
			r.handleSnapshot(m)
		}
	case MsgAppResp:
		r.handleAppendResp(m)
	}
}

func (r *Raft) handleVote(m Message) {
	canVote := r.vote == None || r.vote == m.From
	lastTerm, lastIndex := r.log.lastTerm(), r.log.lastIndex()
	// Section 5.4.1: only vote for candidates whose log is at least as
	// up to date as ours.
	upToDate := m.LastLogTerm > lastTerm || (m.LastLogTerm == lastTerm && m.LastLogIndex >= lastIndex)
	grant := canVote && upToDate && r.role == Follower
	if grant {
		r.vote = m.From
		r.persistHardState()
		r.resetElectionTimer()
	}
	r.send(Message{Type: MsgVoteResp, To: m.From, Granted: grant})
}

func (r *Raft) handleVoteResp(m Message) {
	if r.role != Candidate {
		return
	}
	r.votes[m.From] = m.Granted
	granted := 0
	for _, ok := range r.votes {
		if ok {
			granted++
		}
	}
	if granted >= r.quorum() {
		r.becomeLeader()
	}
}

func (r *Raft) handleAppend(m Message) {
	resp := Message{Type: MsgAppResp, To: m.From, ReadSeq: m.ReadSeq}
	prev, prevTerm, ents := m.PrevLogIndex, m.PrevLogTerm, m.Entries

	if prev < r.log.snapIndex {
		// Our snapshot covers prev. Everything up to snapIndex is committed,
		// so by Leader Completeness it matches the leader's log; skip the
		// overlap and continue from the snapshot boundary.
		skip := r.log.snapIndex - prev
		if uint64(len(ents)) <= skip {
			resp.Success, resp.MatchIndex = true, r.log.snapIndex
			r.send(resp)
			return
		}
		ents = ents[skip:]
		prev, prevTerm = r.log.snapIndex, r.log.snapTerm
	}

	// Consistency check (Figure 2, AppendEntries step 2) with the
	// fast-backtracking hint from section 5.3.
	t, ok := r.log.term(prev)
	if !ok {
		resp.RejectIndex = m.PrevLogIndex
		resp.ConflictIndex = r.log.lastIndex() + 1
		r.send(resp)
		return
	}
	if t != prevTerm {
		resp.RejectIndex = m.PrevLogIndex
		resp.ConflictTerm = t
		resp.ConflictIndex = r.log.firstIndexOfTerm(prev, t)
		r.send(resp)
		return
	}

	// Steps 3 and 4: delete a conflicting suffix, append what is new. An
	// entry we already hold with the same term is never truncated, so a
	// delayed or reordered AppendEntries cannot roll the log back.
	for i, e := range ents {
		if et, ok := r.log.term(e.Index); ok && et == e.Term {
			continue
		}
		if e.Index <= r.commit {
			panic(fmt.Sprintf("raft: node %d asked to overwrite committed entry %d", r.id, e.Index))
		}
		r.log.truncateFrom(e.Index)
		r.log.append(ents[i:]...)
		r.must(r.storage.Append(ents[i:]))
		break
	}

	// Step 5: advance commit, but only as far as this message proved our
	// log matches the leader's.
	lastNew := prev + uint64(len(ents))
	if c := min(m.LeaderCommit, lastNew); c > r.commit {
		r.commit = c
	}
	resp.Success, resp.MatchIndex = true, lastNew
	r.send(resp)
}

func (r *Raft) handleSnapshot(m Message) {
	s := m.Snapshot
	resp := Message{Type: MsgAppResp, To: m.From, ReadSeq: m.ReadSeq, Success: true}
	if s == nil || s.Index <= r.commit {
		// We already have everything the snapshot covers.
		resp.MatchIndex = r.commit
		r.send(resp)
		return
	}
	if t, ok := r.log.term(s.Index); ok && t == s.Term {
		// Our log extends past the snapshot and agrees with it: keep the
		// suffix (Figure 13, step 6).
		r.log.compact(s.Index, s.Term)
	} else {
		r.log = raftLog{snapIndex: s.Index, snapTerm: s.Term}
	}
	r.snap = s
	r.must(r.storage.SetSnapshot(*s, r.log.entries))
	r.commit = s.Index
	r.applied = s.Index
	r.snapToApply = s
	resp.MatchIndex = s.Index
	r.send(resp)
}

func (r *Raft) handleAppendResp(m Message) {
	if r.role != Leader {
		return
	}
	pr := r.prs[m.From]
	if pr == nil {
		return
	}
	pr.recentActive = true
	if m.ReadSeq > pr.readAck {
		pr.readAck = m.ReadSeq
		r.advanceReads()
	}
	if m.Success {
		pr.next = max(pr.next, m.MatchIndex+1)
		if m.MatchIndex > pr.match {
			pr.match = m.MatchIndex
			r.maybeCommit()
			if pr.next <= r.log.lastIndex() {
				r.sendAppend(m.From) // keep streaming without waiting for a heartbeat
			}
		}
		return
	}
	if m.RejectIndex != pr.next-1 {
		return // response to an older probe
	}
	next := m.ConflictIndex
	if m.ConflictTerm != 0 {
		if i, ok := r.log.lastIndexOfTerm(m.ConflictTerm); ok {
			next = i + 1
		}
	}
	// Always move back at least one entry, never behind what is known to match.
	next = max(min(next, pr.next-1), pr.match+1, 1)
	pr.next = next
	r.sendAppend(m.From)
}

// maybeCommit advances the commit index to the highest index replicated on a
// majority, but only if that entry is from the current term (section 5.4.2):
// counting replicas is not enough to commit entries from earlier terms.
func (r *Raft) maybeCommit() {
	matches := make([]uint64, 0, len(r.peers))
	for _, p := range r.peers {
		if p == r.id {
			matches = append(matches, r.log.lastIndex())
		} else {
			matches = append(matches, r.prs[p].match)
		}
	}
	slices.Sort(matches)
	n := matches[len(matches)-r.quorum()]
	if n <= r.commit {
		return
	}
	if t, _ := r.log.term(n); t == r.term {
		r.commit = n
	}
}

// advanceReads releases pending ReadIndex requests whose heartbeat round has
// been acknowledged by a majority.
func (r *Raft) advanceReads() {
	for len(r.pendingReads) > 0 {
		pr := r.pendingReads[0]
		acks := 0
		for _, p := range r.peers {
			if p == r.id || r.prs[p].readAck >= pr.seq {
				acks++
			}
		}
		if acks < r.quorum() {
			return
		}
		r.readStates = append(r.readStates, ReadState{Index: pr.index, ID: pr.id})
		r.pendingReads = r.pendingReads[1:]
	}
}

// ---------------------------------------------------------------------------
// Replication

func (r *Raft) broadcastAppend() {
	for _, p := range r.peers {
		if p != r.id {
			r.sendAppend(p)
		}
	}
	if r.quorum() == 1 {
		r.maybeCommit()
	}
}

func (r *Raft) sendAppend(to int) {
	pr := r.prs[to]
	if pr.next <= r.log.snapIndex {
		// The entries this follower needs have been compacted away.
		r.send(Message{Type: MsgSnap, To: to, Snapshot: r.snap, ReadSeq: r.readSeq})
		return
	}
	prev := pr.next - 1
	prevTerm, _ := r.log.term(prev)
	hi := min(r.log.lastIndex()+1, pr.next+uint64(r.maxEntries))
	r.send(Message{
		Type:         MsgApp,
		To:           to,
		PrevLogIndex: prev,
		PrevLogTerm:  prevTerm,
		Entries:      r.log.slice(pr.next, hi),
		LeaderCommit: r.commit,
		ReadSeq:      r.readSeq,
	})
}

func (r *Raft) appendEntry(e Entry) {
	r.log.append(e)
	r.must(r.storage.Append([]Entry{e}))
	if r.quorum() == 1 {
		r.maybeCommit()
	}
}

func (r *Raft) send(m Message) {
	m.From = r.id
	m.Term = r.term
	r.msgs = append(r.msgs, m)
}

func (r *Raft) persistHardState() {
	r.must(r.storage.SetHardState(HardState{Term: r.term, Vote: r.vote}))
}

func (r *Raft) must(err error) {
	if err != nil {
		// Continuing after a failed durable write could break safety (for
		// example, voting twice in one term after a restart).
		panic(fmt.Sprintf("raft: node %d storage failure: %v", r.id, err))
	}
}
