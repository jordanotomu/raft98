// Package transport provides a raft.Transport that carries messages between
// processes as JSON over HTTP.
package transport

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/jordanotomu/raft98/raft"
)

// Path is the URL path peers post message batches to.
const Path = "/raft/messages"

// HTTP is a raft.Transport that posts batches of JSON-encoded messages to
// peers. Each peer has a bounded queue drained by its own goroutine, so Send
// never blocks: if a peer is slow or down its queue fills and further
// messages are dropped, which Raft tolerates by design.
type HTTP struct {
	self   int
	client *http.Client
	queues map[int]chan raft.Message
	peers  map[int]string
	stop   chan struct{}
	wg     sync.WaitGroup
}

var _ raft.Transport = (*HTTP)(nil)

// NewHTTP creates a transport for node self. peers maps every other node's
// ID to its base URL, e.g. "http://127.0.0.1:7002".
func NewHTTP(self int, peers map[int]string) *HTTP {
	t := &HTTP{
		self:   self,
		client: &http.Client{Timeout: time.Second},
		queues: map[int]chan raft.Message{},
		peers:  map[int]string{},
		stop:   make(chan struct{}),
	}
	for id, addr := range peers {
		if id == self {
			continue
		}
		t.peers[id] = addr
		t.queues[id] = make(chan raft.Message, 1024)
	}
	return t
}

// Start launches one sender goroutine per peer.
func (t *HTTP) Start() {
	for id, q := range t.queues {
		t.wg.Add(1)
		go t.run(t.peers[id], q)
	}
}

// Stop stops the sender goroutines.
func (t *HTTP) Stop() {
	close(t.stop)
	t.wg.Wait()
}

// Send implements raft.Transport.
func (t *HTTP) Send(m raft.Message) {
	q, ok := t.queues[m.To]
	if !ok {
		return
	}
	select {
	case q <- m:
	default: // queue full: drop
	}
}

func (t *HTTP) run(addr string, q chan raft.Message) {
	defer t.wg.Done()
	for {
		var batch []raft.Message
		select {
		case <-t.stop:
			return
		case m := <-q:
			batch = append(batch, m)
		}
	drain:
		for len(batch) < 128 {
			select {
			case m := <-q:
				batch = append(batch, m)
			default:
				break drain
			}
		}
		body, err := json.Marshal(batch)
		if err != nil {
			continue
		}
		resp, err := t.client.Post(addr+Path, "application/json", bytes.NewReader(body))
		if err != nil {
			continue // peer down; Raft will retransmit
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// Handler returns an http.Handler that decodes incoming batches and passes
// each message to step.
func Handler(step func(raft.Message)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var batch []raft.Message
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&batch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, m := range batch {
			step(m)
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
