package transport_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/raft"
	"github.com/jordanotomu/raft98/transport"
)

// node is one real-time raft98 process: HTTP listener, transport, file
// storage and a ticking kv.Server.
type node struct {
	id      int
	ln      net.Listener
	srv     *http.Server
	tr      *transport.HTTP
	kv      *kv.Server
	storage *raft.FileStorage
}

func startNode(t *testing.T, id int, ln net.Listener, addrs map[int]string, dir string) *node {
	t.Helper()
	st, err := raft.OpenFileStorage(dir, raft.FileStorageOptions{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := transport.NewHTTP(id, addrs)
	peers := []int{}
	for p := range addrs {
		peers = append(peers, p)
	}
	s, err := kv.NewServer(kv.Config{
		ID: id, Peers: peers, Storage: st, Transport: tr,
		ElectionTick: 15, HeartbeatTick: 3, SnapshotEvery: 20,
	}, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(transport.Path, transport.Handler(s.Step))
	mux.Handle("/", s.Handler())
	n := &node{id: id, ln: ln, srv: &http.Server{Handler: mux}, tr: tr, kv: s, storage: st}
	go n.srv.Serve(ln)
	tr.Start()
	s.Start()
	return n
}

func (n *node) stop() {
	n.srv.Close()
	n.kv.Stop()
	n.tr.Stop()
	n.storage.Close()
}

// A three-process cluster over real HTTP survives losing its leader, and a
// restarted node recovers its state from disk.
func TestHTTPCluster(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time test")
	}
	addrs := map[int]string{}
	lns := map[int]net.Listener{}
	for id := 1; id <= 3; id++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		lns[id] = ln
		addrs[id] = "http://" + ln.Addr().String()
	}
	dirs := map[int]string{}
	nodes := map[int]*node{}
	for id := 1; id <= 3; id++ {
		dirs[id] = t.TempDir()
		nodes[id] = startNode(t, id, lns[id], addrs, dirs[id])
	}
	defer func() {
		for _, n := range nodes {
			if n != nil {
				n.stop()
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := kv.NewClient(addrs)
	for i := range 30 {
		if err := c.Append(ctx, "log", fmt.Sprint(i%10)); err != nil {
			t.Fatal(err)
		}
	}
	want := "012345678901234567890123456789"
	if v, _, err := c.Get(ctx, "log"); err != nil || v != want {
		t.Fatalf("get = %q, %v", v, err)
	}

	// Kill the leader; the other two elect a new one and keep serving.
	leader := 0
	for id, n := range nodes {
		if n.kv.Status().Role == raft.Leader {
			leader = id
		}
	}
	if leader == 0 {
		t.Fatal("no leader")
	}
	nodes[leader].stop()
	nodes[leader] = nil
	if err := c.Put(ctx, "after", "failover"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := c.Get(ctx, "log"); v != want {
		t.Fatalf("lost data after failover: %q", v)
	}

	// Restart the old leader on the same address from its data directory.
	ln, err := net.Listen("tcp", addrs[leader][len("http://"):])
	if err != nil {
		t.Fatal(err)
	}
	nodes[leader] = startNode(t, leader, ln, addrs, dirs[leader])
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := nodes[leader].kv.Status()
		other := nodes[leader%3+1].kv.Status()
		if st.Applied > 0 && st.Applied >= other.Commit && other.Commit > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("restarted node did not catch up: %+v vs %+v", st, other)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
