package raft

import (
	"slices"
	"sync"
)

// PersistentState is everything a node reloads from Storage after a restart.
type PersistentState struct {
	HardState HardState
	Snapshot  Snapshot // Index == 0 means no snapshot
	Entries   []Entry  // log entries after Snapshot.Index, in order
}

// Storage durably records a node's HardState, log and latest snapshot.
// Raft calls it synchronously and treats any error as fatal, because
// continuing after a failed write could violate safety.
type Storage interface {
	// Load returns the persisted state. A fresh storage returns the zero value.
	Load() (PersistentState, error)
	// SetHardState persists the current term and vote.
	SetHardState(HardState) error
	// Append persists entries. Any previously stored entries with index >=
	// entries[0].Index are discarded first, so Append also handles the
	// truncation a follower performs when it finds a conflicting suffix.
	Append(entries []Entry) error
	// SetSnapshot atomically replaces the stored snapshot and the entire
	// stored log; entries are the log entries that follow the snapshot.
	SetSnapshot(s Snapshot, entries []Entry) error
}

// MemoryStorage is a Storage kept in memory. It survives a simulated crash
// (the Raft object is thrown away, the storage is not), which is what the
// simulator and the persistence tests rely on. It is safe for concurrent use.
type MemoryStorage struct {
	mu    sync.Mutex
	state PersistentState
}

// NewMemoryStorage returns an empty MemoryStorage.
func NewMemoryStorage() *MemoryStorage { return &MemoryStorage{} }

// Load implements Storage.
func (s *MemoryStorage) Load() (PersistentState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return PersistentState{
		HardState: s.state.HardState,
		Snapshot:  s.state.Snapshot,
		Entries:   slices.Clone(s.state.Entries),
	}, nil
}

// SetHardState implements Storage.
func (s *MemoryStorage) SetHardState(hs HardState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.HardState = hs
	return nil
}

// Append implements Storage.
func (s *MemoryStorage) Append(entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Entries = truncateAppend(s.state.Snapshot.Index, s.state.Entries, entries)
	return nil
}

// SetSnapshot implements Storage.
func (s *MemoryStorage) SetSnapshot(snap Snapshot, entries []Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Snapshot = snap
	s.state.Entries = slices.Clone(entries)
	return nil
}

// truncateAppend drops stored entries at or after es[0].Index and appends es.
// base is the index just before stored[0].
func truncateAppend(base uint64, stored, es []Entry) []Entry {
	first := es[0].Index
	if first <= base {
		// Should not happen: Raft never rewrites compacted entries.
		panic("raft: storage append into snapshot")
	}
	keep := min(uint64(len(stored)), first-base-1)
	if keep != first-base-1 {
		panic("raft: storage append leaves a gap")
	}
	return append(stored[:keep:keep], es...)
}
