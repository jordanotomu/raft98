package kv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jordanotomu/raft98/raft"
)

// Server runs a Replica in real time. A goroutine ticks Raft on a wall-clock
// interval, the transport hands incoming messages to Step, and client calls
// block until their operation completes. One mutex serializes everything,
// which is all the single-threaded Replica needs.
type Server struct {
	mu   sync.Mutex
	rep  *Replica
	tick time.Duration

	stop chan struct{}
	done chan struct{}
}

// NewServer creates a Server. tick is the wall-clock length of one Raft tick.
func NewServer(cfg Config, tick time.Duration) (*Server, error) {
	rep, err := NewReplica(cfg)
	if err != nil {
		return nil, err
	}
	return &Server{rep: rep, tick: tick, stop: make(chan struct{}), done: make(chan struct{})}, nil
}

// Start begins ticking.
func (s *Server) Start() {
	go func() {
		defer close(s.done)
		t := time.NewTicker(s.tick)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				s.mu.Lock()
				s.rep.Tick()
				s.mu.Unlock()
			}
		}
	}()
}

// Stop stops ticking and waits for the ticker goroutine to exit.
func (s *Server) Stop() {
	close(s.stop)
	<-s.done
}

// Step delivers a message from a peer.
func (s *Server) Step(m raft.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rep.Step(m)
}

// Status returns the Raft status.
func (s *Server) Status() raft.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rep.Raft().Status()
}

// Do submits op and waits for its result or for ctx to end. If ctx ends
// first the outcome is unknown and Result.Err is ErrRetry.
func (s *Server) Do(ctx context.Context, op Op) Result {
	ch := make(chan Result, 1)
	s.mu.Lock()
	s.rep.Submit(op, func(r Result) { ch <- r })
	s.mu.Unlock()
	select {
	case r := <-ch:
		return r
	case <-ctx.Done():
		return Result{Err: ErrRetry}
	}
}

// Handler serves the client API:
//
//	POST   /kv           JSON Op body; JSON Result (used by Client, supports exactly-once)
//	GET    /kv/{key}     read (linearizable)
//	PUT    /kv/{key}     body is the value
//	DELETE /kv/{key}
//	GET    /status       Raft status as JSON
//
// Responses are a JSON Result. The status is 200 on success, 421 when this
// node is not the leader (Result.Leader carries a hint) and 503 when the
// outcome is unknown and the client should retry.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /kv", func(w http.ResponseWriter, r *http.Request) {
		var op Op
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&op); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.serveOp(w, r, op)
	})
	mux.HandleFunc("GET /kv/{key}", func(w http.ResponseWriter, r *http.Request) {
		s.serveOp(w, r, Op{Kind: OpGet, Key: r.PathValue("key")})
	})
	mux.HandleFunc("PUT /kv/{key}", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.serveOp(w, r, Op{Kind: OpPut, Key: r.PathValue("key"), Value: strings.TrimRight(string(b), "\n")})
	})
	mux.HandleFunc("DELETE /kv/{key}", func(w http.ResponseWriter, r *http.Request) {
		s.serveOp(w, r, Op{Kind: OpDelete, Key: r.PathValue("key")})
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Status())
	})
	return mux
}

func (s *Server) serveOp(w http.ResponseWriter, r *http.Request, op Op) {
	switch op.Kind {
	case OpGet, OpPut, OpAppend, OpDelete:
	default:
		http.Error(w, "unknown op kind", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	res := s.Do(ctx, op)
	code := http.StatusOK
	switch res.Err {
	case ErrWrongLeader:
		code = http.StatusMisdirectedRequest
	case ErrRetry:
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, res)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// ErrUnavailable is returned by Client when no node answered successfully
// before the context ended.
var ErrUnavailable = errors.New("kv: cluster unavailable")
