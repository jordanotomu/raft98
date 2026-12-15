package dashboard

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"unicode"

	"github.com/jordanotomu/raft98/kv"
)

// client plays the part of the store's clients: the person using the Client
// window, and an optional background writer that keeps the log moving.
type client struct {
	d        *Demo
	c        interface{ Now() int64 }
	leader   int        // last node known to have answered as leader
	sessions []*session // reused, so the store's session table stays small
	counter  int
}

// session is one client identity. Raft's exactly-once guarantee holds for a
// client with one write in flight, so every concurrent operation needs its
// own, and a finished one hands it back.
type session struct {
	id, seq uint64
	busy    bool
}

type operation struct {
	view    OpView
	changed bool

	op      kv.Op
	sess    *session
	pinned  bool // ask only the chosen node, and take its answer as final
	quiet   bool // background write: not listed, not logged
	attempt int
	done    bool
	after   func()
}

const (
	attemptMs = 200  // the client tries another node after this long
	giveUpMs  = 2000 // and stops altogether after this long
	pinnedMs  = 700  // patience when a single node was chosen
	autoMs    = 110  // pause between background writes
)

func newClient(d *Demo) *client { return &client{d: d, c: d.c, leader: 1} }

// current reports whether this client's cluster is still the one on show.
// Callbacks scheduled before a reset die with the old cluster, but guard
// against it anyway.
func (cl *client) current() bool { return cl.d.client == cl }

func (cl *client) session() *session {
	for _, s := range cl.sessions {
		if !s.busy {
			return s
		}
	}
	if len(cl.sessions) >= maxPending {
		return nil
	}
	s := &session{id: uint64(len(cl.sessions) + 1)}
	cl.sessions = append(cl.sessions, s)
	return s
}

// autoLoop writes to a few keys, one write at a time, for as long as
// background writes are on.
func (cl *client) autoLoop() {
	cl.d.c.After(autoMs, func() {
		if !cl.current() {
			return
		}
		if !cl.d.autoWrite {
			cl.autoLoop()
			return
		}
		cl.counter++
		op := kv.Op{Kind: kv.OpPut, Key: string(rune('x' + cl.counter%3)), Value: strconv.Itoa(cl.counter)}
		if err := cl.start(op, 0, true, cl.autoLoop); err != nil {
			cl.autoLoop()
		}
	})
}

// submit starts an operation for the person at the keyboard. node 0 means
// "find the leader".
func (cl *client) submit(op kv.Op, node int) (uint64, error) {
	if err := validate(op); err != nil {
		return 0, err
	}
	if node != 0 {
		if err := cl.d.checkNode(node); err != nil {
			return 0, err
		}
	}
	if op.Kind == kv.OpPut || op.Kind == kv.OpAppend {
		for _, n := range cl.d.c.Nodes() {
			if n.Up() {
				data := n.Replica.Store().Data
				if _, ok := data[op.Key]; !ok && len(data) >= maxKeys {
					return 0, fmt.Errorf("the demo holds %d keys. Delete one first", maxKeys)
				}
			}
		}
	}
	if err := cl.start(op, node, false, nil); err != nil {
		return 0, err
	}
	return cl.d.ops[len(cl.d.ops)-1].view.ID, nil
}

func validate(op kv.Op) error {
	switch op.Kind {
	case kv.OpGet, kv.OpPut, kv.OpAppend, kv.OpDelete:
	default:
		return fmt.Errorf("unknown operation %q", op.Kind)
	}
	if op.Key == "" {
		return errors.New("type a key first")
	}
	if len(op.Key) > maxKeyLen || len(op.Value) > maxValLen {
		return fmt.Errorf("keys can be %d characters long and values %d", maxKeyLen, maxValLen)
	}
	for _, r := range op.Key + op.Value {
		if !unicode.IsPrint(r) {
			return errors.New("keys and values must be printable text")
		}
	}
	return nil
}

func (cl *client) start(op kv.Op, node int, quiet bool, after func()) error {
	s := cl.session()
	if s == nil {
		return fmt.Errorf("%d requests are already waiting. Let some finish first", maxPending)
	}
	s.busy = true
	op.ClientID = s.id
	if op.Kind != kv.OpGet {
		s.seq++
		op.Seq = s.seq
	}
	o := &operation{op: op, sess: s, pinned: node != 0, quiet: quiet, after: after}
	if node == 0 {
		node = cl.leader
	}
	d := cl.d
	o.view = OpView{Op: describe(op), Node: node, State: OpWaiting, At: cl.c.Now()}
	if !quiet {
		var last uint64
		if n := len(d.ops); n > 0 {
			last = d.ops[n-1].view.ID
		}
		o.view.ID = last + 1
		d.ops = append(d.ops, o)
		if len(d.ops) > maxOps {
			d.ops = slices.Clone(d.ops[1:])
		}
		d.log(kindClient, 0, "The client asks node %d: %s.", node, o.view.Op)
	}
	patience := int64(giveUpMs)
	if o.pinned {
		patience = pinnedMs
	}
	d.c.After(patience, func() {
		if !o.done {
			cl.finish(o, OpUnknown, fmt.Sprintf("No answer in %d ms. It may or may not take effect.", patience))
		}
	})
	cl.send(o, node)
	return nil
}

func (cl *client) send(o *operation, node int) {
	if o.done || !cl.current() {
		return
	}
	o.attempt++
	a := o.attempt
	o.view.Node, o.view.Attempts, o.changed = node, a, true
	o.view.Detail = fmt.Sprintf("Waiting for node %d", node)
	cl.d.c.Submit(node, o.op, func(res kv.Result) {
		if !o.done && o.attempt == a {
			cl.answer(o, node, res)
		}
	})
	if !o.pinned {
		cl.d.c.After(attemptMs, func() {
			if !o.done && o.attempt == a {
				cl.send(o, cl.other(node))
			}
		})
	}
}

func (cl *client) other(node int) int { return node%len(cl.d.c.Nodes()) + 1 }

func (cl *client) answer(o *operation, node int, res kv.Result) {
	if res.Err == kv.OK {
		cl.leader = node
		o.view.Index = res.Index
		switch {
		case o.op.Kind != kv.OpGet:
			cl.finish(o, OpDone, fmt.Sprintf("Committed as entry %d.", res.Index))
		case res.Found:
			cl.finish(o, OpDone, fmt.Sprintf("%s is %s.", o.op.Key, res.Value))
		default:
			cl.finish(o, OpDone, fmt.Sprintf("%s has no value.", o.op.Key))
		}
		return
	}
	if o.pinned {
		switch {
		case res.Err == kv.ErrRetry:
			cl.finish(o, OpUnknown, fmt.Sprintf("Node %d stopped leading before it could commit this.", node))
		case res.Leader != 0 && res.Leader != node:
			cl.finish(o, OpRefused, fmt.Sprintf("Node %d is not the leader. It says to ask node %d.", node, res.Leader))
		default:
			cl.finish(o, OpRefused, fmt.Sprintf("Node %d is not the leader and does not know who is.", node))
		}
		return
	}
	next := cl.other(node)
	if res.Leader != 0 && res.Leader != node {
		next = res.Leader
	}
	o.attempt++ // the pending timeout belongs to the attempt that just ended
	a := o.attempt
	cl.d.c.After(20, func() {
		if o.attempt == a {
			cl.send(o, next)
		}
	})
}

func (cl *client) finish(o *operation, st OpState, detail string) {
	o.done, o.changed = true, true
	o.sess.busy = false
	o.view.State, o.view.Detail, o.view.Ms = st, detail, cl.c.Now()-o.view.At
	if !o.quiet {
		d := cl.d
		switch st {
		case OpDone:
			d.log(kindClient, 0, "The client hears back after %d ms. %s", o.view.Ms, detail)
		case OpRefused:
			d.log(kindClient, 0, "The client is turned away. %s", detail)
		default:
			d.log(kindClient, 0, "The client gives up on %s. %s", o.view.Op, detail)
		}
	}
	if o.after != nil {
		o.after()
	}
}
