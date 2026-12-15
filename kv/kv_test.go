package kv

import (
	"testing"

	"github.com/jordanotomu/raft98/raft"
)

func TestStoreAppliesWrites(t *testing.T) {
	s := NewStore()
	s.Apply(1, Op{Kind: OpPut, Key: "k", Value: "a"})
	s.Apply(2, Op{Kind: OpAppend, Key: "k", Value: "b"})
	if r := s.Get("k"); r.Value != "ab" || !r.Found {
		t.Fatalf("get = %+v", r)
	}
	if r := s.Apply(3, Op{Kind: OpDelete, Key: "k"}); !r.Found {
		t.Fatal("delete of existing key reported not found")
	}
	if r := s.Get("k"); r.Found {
		t.Fatalf("key survived delete: %+v", r)
	}
}

// A retried write (same client ID and sequence number) that reaches the log
// twice must take effect once, and the retry must see the original result.
func TestStoreDeduplicatesRetries(t *testing.T) {
	s := NewStore()
	op := Op{Kind: OpAppend, Key: "k", Value: "x", ClientID: 7, Seq: 1}
	first := s.Apply(1, op)
	again := s.Apply(2, op)
	if v := s.Get("k").Value; v != "x" {
		t.Fatalf("value = %q after duplicate append, want %q", v, "x")
	}
	if again != first {
		t.Fatalf("retry result %+v differs from original %+v", again, first)
	}
	// An even older request is ignored too.
	s.Apply(3, Op{Kind: OpAppend, Key: "k", Value: "y", ClientID: 7, Seq: 2})
	s.Apply(4, op)
	if v := s.Get("k").Value; v != "xy" {
		t.Fatalf("value = %q, want %q", v, "xy")
	}
}

// Dedup state must survive a snapshot, or a retry that arrives after log
// compaction would be applied a second time.
func TestSnapshotKeepsSessions(t *testing.T) {
	s := NewStore()
	op := Op{Kind: OpAppend, Key: "k", Value: "x", ClientID: 7, Seq: 1}
	s.Apply(1, op)
	r := NewStore()
	if err := r.Restore(s.Snapshot()); err != nil {
		t.Fatal(err)
	}
	r.Apply(2, op)
	if v := r.Get("k").Value; v != "x" {
		t.Fatalf("retry after snapshot applied twice: %q", v)
	}
}

// loopback delivers nothing: a single-node cluster never sends messages.
type loopback struct{}

func (loopback) Send(raft.Message) {}

func newSingle(t *testing.T) *Replica {
	t.Helper()
	r, err := NewReplica(Config{ID: 1, Peers: []int{1}, Storage: raft.NewMemoryStorage(), Transport: loopback{}, SnapshotEvery: 3})
	if err != nil {
		t.Fatal(err)
	}
	for r.Raft().Role() != raft.Leader {
		r.Tick()
	}
	return r
}

func TestReplicaSubmitAndRead(t *testing.T) {
	r := newSingle(t)
	var got []Result
	done := func(res Result) { got = append(got, res) }
	r.Submit(Op{Kind: OpPut, Key: "k", Value: "v", ClientID: 1, Seq: 1}, done)
	r.Submit(Op{Kind: OpGet, Key: "k"}, done)
	if len(got) != 2 || got[0].Err != OK || got[1].Value != "v" || !got[1].Found {
		t.Fatalf("results %+v", got)
	}
}

func TestReplicaSnapshotsAndRestarts(t *testing.T) {
	st := raft.NewMemoryStorage()
	r, _ := NewReplica(Config{ID: 1, Peers: []int{1}, Storage: st, Transport: loopback{}, SnapshotEvery: 3})
	for r.Raft().Role() != raft.Leader {
		r.Tick()
	}
	for i := range 10 {
		r.Submit(Op{Kind: OpAppend, Key: "k", Value: "x", ClientID: 1, Seq: uint64(i + 1)}, func(Result) {})
	}
	if s := r.Raft().Status(); s.SnapIndex == 0 {
		t.Fatalf("no snapshot taken: %+v", s)
	}
	// Restart from storage: snapshot plus log tail rebuild the same state.
	r2, err := NewReplica(Config{ID: 1, Peers: []int{1}, Storage: st, Transport: loopback{}})
	if err != nil {
		t.Fatal(err)
	}
	for r2.Raft().Role() != raft.Leader {
		r2.Tick()
	}
	var res Result
	r2.Submit(Op{Kind: OpGet, Key: "k"}, func(x Result) { res = x })
	if res.Value != "xxxxxxxxxx" {
		t.Fatalf("after restart k = %q", res.Value)
	}
}

func TestFollowerRejectsWithLeaderHint(t *testing.T) {
	r, _ := NewReplica(Config{ID: 2, Peers: []int{1, 2, 3}, Storage: raft.NewMemoryStorage(), Transport: loopback{}})
	r.Step(raft.Message{Type: raft.MsgApp, From: 1, To: 2, Term: 1})
	var res Result
	r.Submit(Op{Kind: OpPut, Key: "k", Value: "v"}, func(x Result) { res = x })
	if res.Err != ErrWrongLeader || res.Leader != 1 {
		t.Fatalf("result %+v", res)
	}
}
