// Package kv is a replicated key-value store built on package raft.
//
// Writes (Put, Append, Delete) go through the Raft log. Each carries a client
// ID and a per-client sequence number, and the state machine remembers the
// last sequence number and result per client, so a write that is retried
// after a timeout or leader change is applied exactly once.
//
// Reads (Get) use Raft's ReadIndex protocol rather than going through the
// log: the leader records its commit index, confirms with a majority that it
// is still leader, waits until that index is applied, and then answers from
// local state. This is linearizable without adding a log entry per read.
package kv

import (
	"encoding/json"
	"fmt"
)

// OpKind is the kind of a key-value operation.
type OpKind string

// Operation kinds. Append exists alongside Put because it is not idempotent:
// applying a retried Append twice changes the value, which makes duplicate
// application visible to the linearizability checker.
const (
	OpGet    OpKind = "get"
	OpPut    OpKind = "put"
	OpAppend OpKind = "append"
	OpDelete OpKind = "delete"
)

// Op is a client request.
type Op struct {
	Kind     OpKind `json:"kind"`
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	ClientID uint64 `json:"client,omitempty"`
	Seq      uint64 `json:"seq,omitempty"`
}

func (o Op) String() string {
	switch o.Kind {
	case OpPut, OpAppend:
		return fmt.Sprintf("%s %s=%q", o.Kind, o.Key, o.Value)
	default:
		return fmt.Sprintf("%s %s", o.Kind, o.Key)
	}
}

// Err is a request-level error code.
type Err string

// Error codes returned in Result.Err.
const (
	OK             Err = ""
	ErrWrongLeader Err = "wrong leader" // retry at Result.Leader, or another node
	ErrRetry       Err = "retry"        // outcome unknown; retry the same op (same ClientID/Seq)
)

// Result is the response to an Op.
type Result struct {
	Value  string `json:"value,omitempty"`
	Found  bool   `json:"found,omitempty"`
	Err    Err    `json:"err,omitempty"`
	Leader int    `json:"leader,omitempty"` // leader hint on ErrWrongLeader
	Index  uint64 `json:"index,omitempty"`  // log index the write was applied at
}

type session struct {
	Seq    uint64 `json:"seq"`
	Result Result `json:"result"`
}

// Store is the deterministic key-value state machine replicated by Raft.
type Store struct {
	Data     map[string]string  `json:"data"`
	Sessions map[uint64]session `json:"sessions"`
	Applied  uint64             `json:"applied"`
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{Data: map[string]string{}, Sessions: map[uint64]session{}}
}

// Apply applies a committed write at the given log index and returns its
// result. Duplicate (already applied) requests return the cached result.
func (s *Store) Apply(index uint64, op Op) Result {
	s.Applied = index
	if op.ClientID != 0 {
		if sess, ok := s.Sessions[op.ClientID]; ok && op.Seq <= sess.Seq {
			if op.Seq == sess.Seq {
				return sess.Result
			}
			// Older than the client's latest request: the client has
			// already seen its response, so the result is never read.
			return Result{}
		}
	}
	res := Result{Index: index}
	switch op.Kind {
	case OpPut:
		s.Data[op.Key] = op.Value
	case OpAppend:
		s.Data[op.Key] += op.Value
	case OpDelete:
		_, res.Found = s.Data[op.Key]
		delete(s.Data, op.Key)
	}
	if op.ClientID != 0 {
		s.Sessions[op.ClientID] = session{Seq: op.Seq, Result: res}
	}
	return res
}

// Get reads a key from local state.
func (s *Store) Get(key string) Result {
	v, ok := s.Data[key]
	return Result{Value: v, Found: ok}
}

// Snapshot serializes the store, including the client session table so that
// exactly-once semantics survive log compaction.
func (s *Store) Snapshot() []byte {
	b, err := json.Marshal(s) // map keys are sorted: snapshots are deterministic
	if err != nil {
		panic(err)
	}
	return b
}

// Restore replaces the store's contents with a snapshot.
func (s *Store) Restore(data []byte) error {
	ns := NewStore()
	if len(data) > 0 {
		if err := json.Unmarshal(data, ns); err != nil {
			return err
		}
	}
	if ns.Data == nil {
		ns.Data = map[string]string{}
	}
	if ns.Sessions == nil {
		ns.Sessions = map[uint64]session{}
	}
	*s = *ns
	return nil
}
