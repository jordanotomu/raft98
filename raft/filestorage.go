package raft

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// FileStorage is a Storage backed by two files in a directory:
//
//   - wal: an append-only write-ahead log of records. Each record is
//     [4-byte length][4-byte CRC-32C][1-byte kind][JSON payload]. A HardState
//     record replaces the previous one; an Entries record truncates any
//     stored entries at or after its first index and appends.
//   - snapshot: the latest snapshot, replaced atomically by write-to-temp,
//     fsync and rename.
//
// Every write is fsynced before returning (unless NoSync is set), so state is
// durable before Raft sends a message that depends on it. On load, a torn or
// corrupt record at the tail of the WAL (a crash mid-write) is discarded.
type FileStorage struct {
	mu     sync.Mutex
	dir    string
	noSync bool
	wal    *os.File
	state  PersistentState
}

// FileStorageOptions tunes FileStorage.
type FileStorageOptions struct {
	// NoSync skips fsync. Only for tests: a power loss may lose acknowledged
	// writes and break Raft's guarantees.
	NoSync bool
}

const (
	recHardState byte = 1
	recEntries   byte = 2

	walName  = "wal"
	snapName = "snapshot"
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// OpenFileStorage opens (creating if needed) a FileStorage in dir.
func OpenFileStorage(dir string, opts FileStorageOptions) (*FileStorage, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &FileStorage{dir: dir, noSync: opts.NoSync}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close closes the WAL file.
func (s *FileStorage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wal == nil {
		return nil
	}
	err := s.wal.Close()
	s.wal = nil
	return err
}

func (s *FileStorage) load() error {
	// Snapshot first: it decides which WAL entries are still relevant.
	if b, err := os.ReadFile(filepath.Join(s.dir, snapName)); err == nil {
		if err := json.Unmarshal(b, &s.state.Snapshot); err != nil {
			return fmt.Errorf("raft: corrupt snapshot file: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	f, err := os.OpenFile(filepath.Join(s.dir, walName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	var all []Entry // every entry in the WAL, possibly from before the snapshot
	good, err := replayWAL(f, func(kind byte, payload []byte) error {
		switch kind {
		case recHardState:
			return json.Unmarshal(payload, &s.state.HardState)
		case recEntries:
			var es []Entry
			if err := json.Unmarshal(payload, &es); err != nil {
				return err
			}
			if len(es) == 0 {
				return nil
			}
			if len(all) > 0 {
				base := all[0].Index - 1
				if es[0].Index <= base || es[0].Index > base+uint64(len(all))+1 {
					return fmt.Errorf("non-contiguous entries at %d", es[0].Index)
				}
				all = append(all[:es[0].Index-base-1], es...)
			} else {
				all = es
			}
			return nil
		}
		return fmt.Errorf("unknown record kind %d", kind)
	})
	if err != nil {
		f.Close()
		return fmt.Errorf("raft: replay wal: %w", err)
	}
	// Drop a torn tail so new records are appended after the last good one.
	if err := f.Truncate(good); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Seek(good, io.SeekStart); err != nil {
		f.Close()
		return err
	}
	s.wal = f
	s.state.Entries = entriesAfterSnapshot(s.state.Snapshot, all)
	return nil
}

// entriesAfterSnapshot keeps the WAL entries that follow snap. If we crashed
// after writing a new snapshot but before rewriting the WAL, the WAL may still
// hold the old log; its suffix is only kept if it agrees with the snapshot at
// the boundary, exactly as InstallSnapshot would have decided.
func entriesAfterSnapshot(snap Snapshot, all []Entry) []Entry {
	if snap.Index == 0 || len(all) == 0 {
		return all
	}
	base := all[0].Index - 1
	switch {
	case base == snap.Index:
		return all
	case base > snap.Index:
		return nil // gap: cannot happen with our write order, be safe
	case base+uint64(len(all)) < snap.Index:
		return nil
	}
	if all[snap.Index-base-1].Term != snap.Term {
		return nil
	}
	return append([]Entry(nil), all[snap.Index-base:]...)
}

// replayWAL calls fn for each intact record and returns the offset just past
// the last one. Reading stops quietly at a truncated or corrupt record.
func replayWAL(r io.Reader, fn func(kind byte, payload []byte) error) (int64, error) {
	br := bufio.NewReader(r)
	var off int64
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return off, nil
		}
		n := binary.LittleEndian.Uint32(hdr[0:4])
		sum := binary.LittleEndian.Uint32(hdr[4:8])
		if n == 0 || n > 1<<30 {
			return off, nil
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(br, body); err != nil {
			return off, nil
		}
		if crc32.Checksum(body, crcTable) != sum {
			return off, nil
		}
		if err := fn(body[0], body[1:]); err != nil {
			return off, err
		}
		off += 8 + int64(n)
	}
}

func encodeRecord(kind byte, v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	body := append([]byte{kind}, payload...)
	rec := make([]byte, 8, 8+len(body))
	binary.LittleEndian.PutUint32(rec[0:4], uint32(len(body)))
	binary.LittleEndian.PutUint32(rec[4:8], crc32.Checksum(body, crcTable))
	return append(rec, body...), nil
}

func (s *FileStorage) writeRecord(kind byte, v any) error {
	if s.wal == nil {
		return errors.New("raft: storage closed")
	}
	rec, err := encodeRecord(kind, v)
	if err != nil {
		return err
	}
	if _, err := s.wal.Write(rec); err != nil {
		return err
	}
	return s.sync(s.wal)
}

func (s *FileStorage) sync(f *os.File) error {
	if s.noSync {
		return nil
	}
	return f.Sync()
}

// Load implements Storage.
func (s *FileStorage) Load() (PersistentState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return PersistentState{
		HardState: s.state.HardState,
		Snapshot:  s.state.Snapshot,
		Entries:   append([]Entry(nil), s.state.Entries...),
	}, nil
}

// SetHardState implements Storage.
func (s *FileStorage) SetHardState(hs HardState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeRecord(recHardState, hs); err != nil {
		return err
	}
	s.state.HardState = hs
	return nil
}

// Append implements Storage.
func (s *FileStorage) Append(entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeRecord(recEntries, entries); err != nil {
		return err
	}
	s.state.Entries = truncateAppend(s.state.Snapshot.Index, s.state.Entries, entries)
	return nil
}

// SetSnapshot implements Storage. It writes the snapshot file, then rewrites
// the WAL to hold only the current HardState and the entries after the
// snapshot. Both steps are atomic renames, and load tolerates a crash
// between them.
func (s *FileStorage) SetSnapshot(snap Snapshot, entries []Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := s.atomicWrite(snapName, b); err != nil {
		return err
	}

	var buf []byte
	hs, err := encodeRecord(recHardState, s.state.HardState)
	if err != nil {
		return err
	}
	buf = append(buf, hs...)
	if len(entries) > 0 {
		es, err := encodeRecord(recEntries, entries)
		if err != nil {
			return err
		}
		buf = append(buf, es...)
	}
	if s.wal != nil {
		s.wal.Close()
		s.wal = nil
	}
	if err := s.atomicWrite(walName, buf); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, walName), os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	s.wal = f
	s.state.Snapshot = snap
	s.state.Entries = append([]Entry(nil), entries...)
	return nil
}

func (s *FileStorage) atomicWrite(name string, data []byte) error {
	tmp := filepath.Join(s.dir, name+".tmp")
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := s.sync(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, name)); err != nil {
		return err
	}
	if s.noSync {
		return nil
	}
	// Persist the rename itself.
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
