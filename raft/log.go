package raft

import "fmt"

// raftLog is the in-memory log. Entries up to snapIndex have been compacted
// into a snapshot; entries[i] holds index snapIndex+1+i.
type raftLog struct {
	snapIndex uint64
	snapTerm  uint64
	entries   []Entry
}

func (l *raftLog) lastIndex() uint64 { return l.snapIndex + uint64(len(l.entries)) }

func (l *raftLog) lastTerm() uint64 {
	t, _ := l.term(l.lastIndex())
	return t
}

// term returns the term of the entry at index i. ok is false if i is beyond
// the end of the log or has been compacted away (other than the snapshot's
// own last index, whose term is remembered).
func (l *raftLog) term(i uint64) (t uint64, ok bool) {
	switch {
	case i == l.snapIndex:
		return l.snapTerm, true
	case i < l.snapIndex || i > l.lastIndex():
		return 0, false
	}
	return l.entries[i-l.snapIndex-1].Term, true
}

// entry returns the entry at index i, which must be in (snapIndex, lastIndex].
func (l *raftLog) entry(i uint64) Entry {
	if i <= l.snapIndex || i > l.lastIndex() {
		panic(fmt.Sprintf("raft: entry %d out of range (%d, %d]", i, l.snapIndex, l.lastIndex()))
	}
	return l.entries[i-l.snapIndex-1]
}

// slice returns a copy of the entries in [lo, hi). lo must be > snapIndex.
func (l *raftLog) slice(lo, hi uint64) []Entry {
	if lo >= hi {
		return nil
	}
	if lo <= l.snapIndex || hi > l.lastIndex()+1 {
		panic(fmt.Sprintf("raft: slice [%d, %d) out of range (%d, %d]", lo, hi, l.snapIndex, l.lastIndex()))
	}
	out := make([]Entry, hi-lo)
	copy(out, l.entries[lo-l.snapIndex-1:hi-l.snapIndex-1])
	return out
}

// truncateFrom removes every entry with index >= i.
func (l *raftLog) truncateFrom(i uint64) {
	if i <= l.snapIndex {
		panic(fmt.Sprintf("raft: truncate at %d would cut into snapshot at %d", i, l.snapIndex))
	}
	if i > l.lastIndex() {
		return
	}
	l.entries = l.entries[:i-l.snapIndex-1]
}

// append adds entries that must directly follow the current last index.
func (l *raftLog) append(es ...Entry) {
	for _, e := range es {
		if e.Index != l.lastIndex()+1 {
			panic(fmt.Sprintf("raft: append index %d after last %d", e.Index, l.lastIndex()))
		}
		l.entries = append(l.entries, e)
	}
}

// compact discards entries up to and including index, which becomes the new
// snapshot boundary with the given term. Entries after index are kept.
func (l *raftLog) compact(index, term uint64) {
	if index <= l.snapIndex {
		return
	}
	var rest []Entry
	if index < l.lastIndex() {
		rest = make([]Entry, l.lastIndex()-index)
		copy(rest, l.entries[index-l.snapIndex:])
	}
	l.snapIndex, l.snapTerm, l.entries = index, term, rest
}

// firstIndexOfTerm walks back from index i (whose entry has term t) to the
// first index in the log holding term t.
func (l *raftLog) firstIndexOfTerm(i, t uint64) uint64 {
	for i-1 > l.snapIndex {
		if pt, _ := l.term(i - 1); pt != t {
			break
		}
		i--
	}
	return i
}

// lastIndexOfTerm returns the last index whose entry has term t, scanning the
// in-memory entries only.
func (l *raftLog) lastIndexOfTerm(t uint64) (uint64, bool) {
	for k := len(l.entries) - 1; k >= 0; k-- {
		switch e := l.entries[k]; {
		case e.Term == t:
			return e.Index, true
		case e.Term < t:
			return 0, false
		}
	}
	return 0, false
}
