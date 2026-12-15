package dashboard

import (
	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/raft"
)

// Frame is one update sent to every browser. Most frames carry only what
// happened since the previous one; a Full frame carries everything needed to
// draw the screen from scratch, and replaces what the browser had.
type Frame struct {
	Full      bool       `json:"full,omitempty"`
	Seq       uint64     `json:"seq"`   // commands carried out so far; see Demo.do
	T         float64    `json:"t"`     // simulated milliseconds
	Speed     float64    `json:"speed"` // simulated time per wall-clock time
	Running   bool       `json:"running"`
	Split     bool       `json:"split"`           // is the network partitioned?
	Sides     []int      `json:"sides"`           // 0 = side A, 1 = side B, by node
	Loss      float64    `json:"loss"`            // message loss probability
	AutoWrite bool       `json:"autoWrite"`       // background writes on?
	Timing    *Timing    `json:"timing,omitzero"` // full frames only
	Nodes     []NodeView `json:"nodes"`
	Msgs      []Wire     `json:"msgs,omitempty"`   // sent since the last frame
	Hidden    int        `json:"hidden,omitempty"` // messages left out of Msgs to bound the frame
	Events    []LogEvent `json:"events,omitempty"`
	Ops       []OpView   `json:"ops,omitempty"` // client operations that changed
}

// Timing holds the cluster's fixed parameters, in simulated milliseconds.
type Timing struct {
	TickMs        int64  `json:"tickMs"`
	ElectionMinMs int64  `json:"electionMinMs"`
	ElectionMaxMs int64  `json:"electionMaxMs"`
	HeartbeatMs   int64  `json:"heartbeatMs"`
	DelayMinMs    int64  `json:"delayMinMs"`
	DelayMaxMs    int64  `json:"delayMaxMs"`
	SnapshotEvery uint64 `json:"snapshotEvery"`
}

// NodeView is one node as its window shows it. For a crashed node it is what
// survives on disk.
type NodeView struct {
	raft.Status
	Up    bool  `json:"up"`
	Votes []int `json:"votes,omitempty"`
	// Tail[i] is the log entry at index First+i. Only the end of the log is
	// sent.
	First uint64 `json:"first"`
	Tail  []Cell `json:"tail"`
}

// Cell is a log entry small enough to send many times a second. An entry with
// no key is the empty one a leader opens its term with.
type Cell struct {
	Term   uint64 `json:"t"`
	Key    string `json:"k,omitempty"`
	Value  string `json:"v,omitempty"`
	Delete bool   `json:"d,omitempty"`
}

// Wire is a message in flight. Node 0 is the client.
type Wire struct {
	ID    uint64 `json:"id"`
	Type  string `json:"type"`
	From  int    `json:"from"`
	To    int    `json:"to"`
	Term  uint64 `json:"term,omitempty"`
	N     int    `json:"n,omitempty"` // entries carried, or last index of a snapshot
	OK    bool   `json:"ok,omitempty"`
	Sent  int64  `json:"sent"`
	Due   int64  `json:"due"`
	Lost  bool   `json:"lost,omitempty"`
	Label string `json:"label,omitempty"`
}

// LogEvent is a line in the event log.
type LogEvent struct {
	ID   uint64 `json:"id"`
	At   int64  `json:"at"`
	Kind string `json:"kind"` // see the kind constants
	Node int    `json:"node,omitempty"`
	Text string `json:"text"`
}

// Event log kinds, which are also the categories the browser can filter by.
const (
	kindElection = "election"
	kindLeader   = "leader"
	kindLog      = "log"
	kindSnapshot = "snapshot"
	kindFault    = "fault"
	kindClient   = "client"
)

// OpState is where a client operation stands.
type OpState string

// Client operation states. Unknown means the client stopped waiting: the
// write may or may not take effect.
const (
	OpWaiting OpState = "waiting"
	OpDone    OpState = "done"
	OpRefused OpState = "refused"
	OpUnknown OpState = "unknown"
)

// OpView is a client operation as the Client window shows it.
type OpView struct {
	ID       uint64  `json:"id"`
	Op       string  `json:"op"`
	Node     int     `json:"node"` // node asked last
	State    OpState `json:"state"`
	Detail   string  `json:"detail"`
	At       int64   `json:"at"`
	Ms       int64   `json:"ms"` // how long it took, once finished
	Attempts int     `json:"attempts"`
	Index    uint64  `json:"index,omitempty"` // log index of a completed write
}

// Detail is everything about one node, for its Properties dialog.
type Detail struct {
	NodeView
	Entries  []EntryView         `json:"entries"` // newest first
	Data     []KeyValue          `json:"data"`    // sorted by key
	Progress []raft.PeerProgress `json:"progress,omitempty"`
}

// EntryView is a log entry with its command spelled out.
type EntryView struct {
	Index     uint64 `json:"index"`
	Term      uint64 `json:"term"`
	Command   string `json:"command"`
	Committed bool   `json:"committed"`
}

// KeyValue is one stored pair.
type KeyValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

const (
	tailLen    = 12  // log entries per node in a frame
	maxWire    = 400 // messages per frame
	maxEvents  = 500 // event log lines kept for browsers that connect later
	maxOps     = 40  // client operations kept
	maxKeys    = 100 // keys the demo store will hold
	maxKeyLen  = 16
	maxValLen  = 32
	maxPending = 16 // client operations in flight
)

func describe(op kv.Op) string {
	switch op.Kind {
	case kv.OpPut:
		return "put " + op.Key + "=" + op.Value
	case kv.OpAppend:
		return "append " + op.Key + "+=" + op.Value
	}
	return string(op.Kind) + " " + op.Key
}
