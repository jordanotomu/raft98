package raft

import (
	"encoding/json"
	"math/rand/v2"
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

// If a crash leaves a new snapshot next to a WAL that does not lead up to it,
// opening the storage must also repair the WAL on disk. Otherwise entries
// appended after the restart sit behind the stale log, and the next open
// either fails or throws those acknowledged entries away.
func TestFileStorageAppendAfterInterruptedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stale []Entry
	}{
		{"stale log shorter than the snapshot", entries(1, 3, 1)},
		{"stale log conflicts with the snapshot", entries(1, 10, 1)},
		{"stale log agrees with the snapshot", entries(1, 6, 3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s := reopen(t, dir)
			s.SetHardState(HardState{Term: 3, Vote: 2})
			s.Append(tc.stale)
			s.Close()
			os.WriteFile(filepath.Join(dir, snapName), []byte(`{"index":6,"term":3}`), 0o644)

			s = reopen(t, dir) // first restart: the snapshot wins
			if err := s.Append(entries(7, 8, 3)); err != nil {
				t.Fatal(err)
			}
			s.Close()

			s, err := OpenFileStorage(dir, FileStorageOptions{NoSync: true}) // second restart
			if err != nil {
				t.Fatalf("node cannot start again: %v", err)
			}
			defer s.Close()
			st, _ := s.Load()
			if got := indexTerms(st.Entries); !slices.Equal(got, indexTerms(entries(7, 8, 3))) {
				t.Fatalf("acknowledged entries lost: have %v, want 7 and 8", got)
			}
			if st.HardState != (HardState{Term: 3, Vote: 2}) {
				t.Fatalf("hard state %+v", st.HardState)
			}
		})
	}
}

// Only the last record can be torn by a crash, because each one is synced
// before the next is written. A bad record with more log after it is disk
// corruption: dropping what follows would forget acknowledged entries.
func TestFileStorageRefusesCorruptMiddle(t *testing.T) {
	dir := t.TempDir()
	s := reopen(t, dir)
	s.Append(entries(1, 3, 1))
	s.Append(entries(4, 6, 1))
	s.Close()
	p := filepath.Join(dir, walName)
	b, _ := os.ReadFile(p)
	b[12] ^= 0x40
	os.WriteFile(p, b, 0o644)
	if s, err := OpenFileStorage(dir, FileStorageOptions{NoSync: true}); err == nil {
		st, _ := s.Load()
		s.Close()
		t.Fatalf("opened a corrupt WAL with %d of 6 entries", len(st.Entries))
	}
}

// FileStorage must always reload as if it were the in-memory storage, through
// any sequence of writes with a crash after any of them: between the two
// renames of SetSnapshot, or halfway through writing a WAL record.
func TestFileStorageMatchesModelAcrossCrashes(t *testing.T) {
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 1))
		dir := t.TempDir()
		s, model := reopen(t, dir), NewMemoryStorage()
		term := uint64(1)
		for step := range 60 {
			st, _ := model.Load()
			last := st.Snapshot.Index + uint64(len(st.Entries))
			crash := false
			switch rng.IntN(6) {
			case 0:
				term++
				hs := HardState{Term: term, Vote: rng.IntN(4)}
				s.SetHardState(hs)
				model.SetHardState(hs)
			case 1, 2, 3: // append, sometimes over a conflicting suffix
				first := last + 1
				if n := len(st.Entries); n > 0 && rng.IntN(3) == 0 {
					first -= uint64(1 + rng.IntN(n))
				}
				es := entries(first, first+rng.Uint64N(4), term)
				if rng.IntN(5) == 0 { // torn: never acknowledged, so the model does not have it
					rec, _ := encodeRecord(recEntries, es)
					s.wal.Write(rec[:rng.IntN(len(rec))])
					crash = true
					break
				}
				s.Append(es)
				model.Append(es)
			case 4, 5: // compact our own log, or install a snapshot from a leader
				snap := Snapshot{Term: term}
				var rest []Entry
				if n := len(st.Entries); n > 0 && rng.IntN(2) == 0 {
					k := rng.IntN(n)
					snap.Index, snap.Term, rest = st.Entries[k].Index, st.Entries[k].Term, st.Entries[k+1:]
				} else {
					term++
					snap.Index, snap.Term = last+rng.Uint64N(5)+1, term
				}
				if rng.IntN(3) == 0 {
					b, _ := json.Marshal(snap)
					s.atomicWrite(snapName, b)
					crash = true
				} else {
					s.SetSnapshot(snap, rest)
				}
				model.SetSnapshot(snap, rest)
			}
			if crash || rng.IntN(8) == 0 {
				s.Close()
				var err error
				if s, err = OpenFileStorage(dir, FileStorageOptions{NoSync: true}); err != nil {
					t.Fatalf("seed %d step %d: cannot reopen: %v", seed, step, err)
				}
			}
			got, _ := s.Load()
			want, _ := model.Load()
			if got.HardState != want.HardState || got.Snapshot.Index != want.Snapshot.Index ||
				got.Snapshot.Term != want.Snapshot.Term || !slices.Equal(indexTerms(got.Entries), indexTerms(want.Entries)) {
				t.Fatalf("seed %d step %d: storage diverged from the model\n got %+v\nwant %+v", seed, step, got, want)
			}
		}
		s.Close()
	}
}
