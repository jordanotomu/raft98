package raft

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func entries(lo, hi, term uint64) []Entry {
	var es []Entry
	for i := lo; i <= hi; i++ {
		es = append(es, Entry{Index: i, Term: term, Data: []byte{byte(i)}})
	}
	return es
}

func reopen(t *testing.T, dir string) *FileStorage {
	t.Helper()
	s, err := OpenFileStorage(dir, FileStorageOptions{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func indexTerms(es []Entry) [][2]uint64 {
	var out [][2]uint64
	for _, e := range es {
		out = append(out, [2]uint64{e.Index, e.Term})
	}
	return out
}

func TestFileStorageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := reopen(t, dir)
	s.SetHardState(HardState{Term: 3, Vote: 2})
	s.Append(entries(1, 5, 1))
	s.Append(entries(4, 6, 2)) // truncates 4..5 from term 1
	s.SetHardState(HardState{Term: 4, Vote: 0})
	s.Close()

	st, err := reopen(t, dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.HardState != (HardState{Term: 4}) {
		t.Fatalf("hard state %+v", st.HardState)
	}
	want := indexTerms(append(entries(1, 3, 1), entries(4, 6, 2)...))
	if got := indexTerms(st.Entries); !slices.Equal(got, want) {
		t.Fatalf("entries %v, want %v", got, want)
	}
}

func TestFileStorageTornTail(t *testing.T) {
	dir := t.TempDir()
	s := reopen(t, dir)
	s.Append(entries(1, 3, 1))
	s.Close()
	// Simulate a crash in the middle of writing the next record.
	rec, _ := encodeRecord(recEntries, entries(4, 4, 1))
	f, _ := os.OpenFile(filepath.Join(dir, walName), os.O_APPEND|os.O_WRONLY, 0)
	f.Write(rec[:len(rec)-3])
	f.Close()

	s = reopen(t, dir)
	st, _ := s.Load()
	if len(st.Entries) != 3 {
		t.Fatalf("got %d entries, want the 3 intact ones", len(st.Entries))
	}
	// New writes land after the last good record, not after the garbage.
	s.Append(entries(4, 5, 1))
	s.Close()
	st, _ = reopen(t, dir).Load()
	if got := indexTerms(st.Entries); !slices.Equal(got, indexTerms(entries(1, 5, 1))) {
		t.Fatalf("entries after recovery %v", got)
	}
}

func TestFileStorageSnapshot(t *testing.T) {
	dir := t.TempDir()
	s := reopen(t, dir)
	s.SetHardState(HardState{Term: 2, Vote: 1})
	s.Append(entries(1, 10, 2))
	snap := Snapshot{Index: 7, Term: 2, Data: []byte("state")}
	if err := s.SetSnapshot(snap, entries(8, 10, 2)); err != nil {
		t.Fatal(err)
	}
	s.Append(entries(11, 12, 2))
	s.Close()

	st, _ := reopen(t, dir).Load()
	if st.Snapshot.Index != 7 || string(st.Snapshot.Data) != "state" {
		t.Fatalf("snapshot %+v", st.Snapshot)
	}
	if st.HardState != (HardState{Term: 2, Vote: 1}) {
		t.Fatalf("hard state lost across WAL rewrite: %+v", st.HardState)
	}
	if got := indexTerms(st.Entries); !slices.Equal(got, indexTerms(entries(8, 12, 2))) {
		t.Fatalf("entries %v", got)
	}
}

// A crash after the snapshot file is renamed but before the WAL is rewritten
// leaves the old WAL in place; load must reconcile the two.
func TestFileStorageCrashBetweenSnapshotAndWAL(t *testing.T) {
	t.Run("matching suffix kept", func(t *testing.T) {
		dir := t.TempDir()
		s := reopen(t, dir)
		s.Append(entries(1, 10, 1))
		s.Close()
		os.WriteFile(filepath.Join(dir, snapName), []byte(`{"index":6,"term":1}`), 0o644)
		st, _ := reopen(t, dir).Load()
		if got := indexTerms(st.Entries); !slices.Equal(got, indexTerms(entries(7, 10, 1))) {
			t.Fatalf("entries %v", got)
		}
	})
	t.Run("conflicting log discarded", func(t *testing.T) {
		dir := t.TempDir()
		s := reopen(t, dir)
		s.Append(entries(1, 10, 1))
		s.Close()
		os.WriteFile(filepath.Join(dir, snapName), []byte(`{"index":6,"term":3}`), 0o644)
		st, _ := reopen(t, dir).Load()
		if len(st.Entries) != 0 {
			t.Fatalf("kept %d entries that conflict with the snapshot", len(st.Entries))
		}
	})
}

// A Raft node backed by FileStorage comes back with its term, vote and log.
func TestRaftRestartFromFileStorage(t *testing.T) {
	dir := t.TempDir()
	s := reopen(t, dir)
	r, err := New(Config{ID: 1, Peers: []int{1}, Storage: s})
	if err != nil {
		t.Fatal(err)
	}
	for r.Role() != Leader {
		r.Tick()
	}
	r.Propose([]byte("a"))
	r.Propose([]byte("b"))
	r.Ready()
	before := r.Status()
	s.Close()

	r2, err := New(Config{ID: 1, Peers: []int{1}, Storage: reopen(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	after := r2.Status()
	if after.Term != before.Term || after.Vote != 1 || after.LastIndex != before.LastIndex {
		t.Fatalf("before %+v, after %+v", before, after)
	}
}
