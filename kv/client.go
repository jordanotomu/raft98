package kv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jordanotomu/raft98/raft"
)

// Client talks to a raft98 cluster over HTTP. It finds the leader by
// following hints, retries on timeouts and leader changes, and tags every
// write with a client ID and sequence number so retries are applied exactly
// once. A Client issues one operation at a time.
type Client struct {
	mu     sync.Mutex
	addrs  map[int]string // node ID -> base URL, e.g. http://127.0.0.1:7001
	ids    []int
	leader int
	id     uint64
	seq    uint64
	http   *http.Client
}

// NewClient returns a client for the given nodes.
func NewClient(addrs map[int]string) *Client {
	var b [8]byte
	rand.Read(b[:])
	c := &Client{
		addrs: addrs,
		id:    binary.LittleEndian.Uint64(b[:]) | 1,
		http:  &http.Client{Timeout: 4 * time.Second},
	}
	for id := range addrs {
		c.ids = append(c.ids, id)
	}
	slices.Sort(c.ids)
	c.leader = c.ids[0]
	return c
}

// Get reads key.
func (c *Client) Get(ctx context.Context, key string) (value string, found bool, err error) {
	r, err := c.Do(ctx, Op{Kind: OpGet, Key: key})
	return r.Value, r.Found, err
}

// Put sets key to value.
func (c *Client) Put(ctx context.Context, key, value string) error {
	_, err := c.Do(ctx, Op{Kind: OpPut, Key: key, Value: value})
	return err
}

// Append appends value to key.
func (c *Client) Append(ctx context.Context, key, value string) error {
	_, err := c.Do(ctx, Op{Kind: OpAppend, Key: key, Value: value})
	return err
}

// Delete removes key.
func (c *Client) Delete(ctx context.Context, key string) error {
	_, err := c.Do(ctx, Op{Kind: OpDelete, Key: key})
	return err
}

// Do runs op until it succeeds or ctx ends.
func (c *Client) Do(ctx context.Context, op Op) (Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if op.Kind != OpGet {
		c.seq++
		op.ClientID, op.Seq = c.id, c.seq
	}
	body, err := json.Marshal(op)
	if err != nil {
		return Result{}, err
	}
	backoff := 20 * time.Millisecond
	hops := 0
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		target := c.leader
		res, err := c.post(ctx, target, body)
		if err == nil && res.Err == OK {
			return res, nil
		}
		switch {
		case err == nil && res.Err == ErrWrongLeader && res.Leader != 0 && res.Leader != target && hops < 3:
			c.leader = res.Leader
			hops++
			continue // follow the hint right away
		case err == nil && res.Err == ErrRetry && res.Leader != 0:
			c.leader = res.Leader
		default:
			c.leader = c.next(target)
		}
		hops = 0
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 500*time.Millisecond)
	}
}

func (c *Client) next(id int) int {
	i := slices.Index(c.ids, id)
	return c.ids[(i+1)%len(c.ids)]
}

func (c *Client) post(ctx context.Context, id int, body []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.addrs[id]+"/kv", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	var res Result
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return Result{}, err
	}
	return res, nil
}

// FetchStatus asks one node for its Raft status.
func FetchStatus(ctx context.Context, addr string) (raft.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var st raft.Status
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+"/status", nil)
	if err != nil {
		return st, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	return st, json.NewDecoder(resp.Body).Decode(&st)
}
