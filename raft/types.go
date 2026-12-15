// Package raft implements the Raft consensus algorithm as described in
// "In Search of an Understandable Consensus Algorithm (Extended Version)"
// by Ongaro and Ousterhout.
//
// The core type, Raft, is a deterministic state machine: it has no goroutines,
// timers or network code of its own. Time advances only when the caller calls
// Tick, and messages arrive only when the caller calls Step. Everything Raft
// wants to do in response (send messages, apply committed entries, install a
// snapshot, answer a linearizable read) is collected and handed back through
// Ready. Durable state is written synchronously to a Storage before any
// message that depends on it is released, so a caller may send the messages
// from Ready as soon as it receives them.
//
// Keeping the core free of concurrency makes it possible to drive it from a
// seeded discrete-event simulator (package sim) where every run is exactly
// reproducible, and from a real-time driver with an HTTP transport (packages
// kv and transport) without changing a line of the algorithm.
package raft

import "fmt"

// None is the zero node ID, used for "no vote" and "no known leader".
// Real node IDs start at 1.
const None = 0

// Role is the role a node plays in the current term.
type Role int

// The three Raft roles.
const (
	Follower Role = iota
	Candidate
	Leader
)

func (r Role) String() string {
	switch r {
	case Follower:
		return "follower"
	case Candidate:
		return "candidate"
	case Leader:
		return "leader"
	}
	return fmt.Sprintf("Role(%d)", int(r))
}

// Entry is a single log entry. An entry with nil Data is a no-op, which a new
// leader appends at the start of its term so it can commit entries from
// earlier terms (paper section 5.4.2) and serve ReadIndex requests (section 8).
type Entry struct {
	Index uint64 `json:"index"`
	Term  uint64 `json:"term"`
	Data  []byte `json:"data,omitempty"`
}

// HardState is the per-node state that must survive a crash: the latest term
// the node has seen and whom it voted for in that term.
type HardState struct {
	Term uint64 `json:"term"`
	Vote int    `json:"vote"`
}

// Snapshot is a point-in-time image of the application state machine that
// replaces every log entry up to and including Index.
type Snapshot struct {
	Index uint64 `json:"index"`
	Term  uint64 `json:"term"`
	Data  []byte `json:"data,omitempty"`
}

// MsgType identifies the RPC a Message carries.
type MsgType int

// Message types. Raft's RPCs are modelled as one-way messages; a response is
// just another message travelling in the opposite direction.
const (
	MsgVote     MsgType = iota + 1 // RequestVote
	MsgVoteResp                    // RequestVote response
	MsgApp                         // AppendEntries (also the heartbeat)
	MsgAppResp                     // AppendEntries / InstallSnapshot response
	MsgSnap                        // InstallSnapshot
)

func (t MsgType) String() string {
	switch t {
	case MsgVote:
		return "RequestVote"
	case MsgVoteResp:
		return "RequestVoteResp"
	case MsgApp:
		return "AppendEntries"
	case MsgAppResp:
		return "AppendEntriesResp"
	case MsgSnap:
		return "InstallSnapshot"
	}
	return fmt.Sprintf("MsgType(%d)", int(t))
}

// Message is the unit of communication between Raft nodes. Only the fields
// relevant to Type are set.
type Message struct {
	Type MsgType `json:"type"`
	From int     `json:"from"`
	To   int     `json:"to"`
	Term uint64  `json:"term"`

	// RequestVote.
	LastLogIndex uint64 `json:"lastLogIndex,omitempty"`
	LastLogTerm  uint64 `json:"lastLogTerm,omitempty"`

	// AppendEntries.
	PrevLogIndex uint64  `json:"prevLogIndex,omitempty"`
	PrevLogTerm  uint64  `json:"prevLogTerm,omitempty"`
	Entries      []Entry `json:"entries,omitempty"`
	LeaderCommit uint64  `json:"leaderCommit,omitempty"`

	// ReadSeq is stamped on AppendEntries by the leader and echoed in the
	// response. A response proves the follower still accepted this leader at
	// the time the request with that sequence number was sent; ReadIndex
	// uses it to confirm leadership without writing to the log.
	ReadSeq uint64 `json:"readSeq,omitempty"`

	// RequestVote response.
	Granted bool `json:"granted,omitempty"`

	// AppendEntries response. On success MatchIndex is the highest index the
	// follower knows to match the leader's log. On failure RejectIndex echoes
	// the rejected PrevLogIndex, and ConflictTerm / ConflictIndex carry the
	// fast-backtracking hint: the term of the follower's conflicting entry
	// (0 if its log is too short) and the first index it holds for that term
	// (or its last index + 1).
	Success       bool   `json:"success,omitempty"`
	MatchIndex    uint64 `json:"matchIndex,omitempty"`
	RejectIndex   uint64 `json:"rejectIndex,omitempty"`
	ConflictTerm  uint64 `json:"conflictTerm,omitempty"`
	ConflictIndex uint64 `json:"conflictIndex,omitempty"`

	// InstallSnapshot. The snapshot is sent whole; chunking is on the roadmap.
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// ReadState reports that a ReadIndex request is ready: once the state machine
// has applied every entry up to Index, a read issued with ID may be served
// from local state and is linearizable.
type ReadState struct {
	Index uint64 `json:"index"`
	ID    uint64 `json:"id"`
}

// Ready bundles the work Raft hands back to its driver. The driver must, in
// order: send Messages, restore Snapshot (if non-nil) into the state machine,
// apply CommittedEntries, and then record ReadStates.
//
// Durable state has already been written to Storage by the time Ready is
// returned, so Messages may be sent immediately.
type Ready struct {
	Messages         []Message
	Snapshot         *Snapshot
	CommittedEntries []Entry
	ReadStates       []ReadState
}

// Status is a read-only view of a node's state for observers such as the
// dashboard and the test checkers.
type Status struct {
	ID        int    `json:"id"`
	Role      Role   `json:"-"`
	RoleName  string `json:"role"`
	Term      uint64 `json:"term"`
	Vote      int    `json:"votedFor"`
	Leader    int    `json:"leader"`
	Commit    uint64 `json:"commit"`
	Applied   uint64 `json:"applied"`
	LastIndex uint64 `json:"lastIndex"`
	LastTerm  uint64 `json:"lastTerm"`
	SnapIndex uint64 `json:"snapIndex"`
	SnapTerm  uint64 `json:"snapTerm"`
	// ElectionElapsed and ElectionTimeout show how close a follower or
	// candidate is to starting an election (in ticks).
	ElectionElapsed int `json:"electionElapsed"`
	ElectionTimeout int `json:"electionTimeout"`
}

// PeerProgress is what a leader knows about one follower.
type PeerProgress struct {
	ID     int    `json:"id"`
	Next   uint64 `json:"next"`   // nextIndex: the next entry to send
	Match  uint64 `json:"match"`  // matchIndex: highest entry known to be replicated there
	Active bool   `json:"active"` // answered since the last quorum check
}
