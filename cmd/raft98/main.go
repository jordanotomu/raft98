// Command raft98 runs the slow-motion cluster demo, real raft98 nodes, and a
// small client for talking to them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jordanotomu/raft98/dashboard"
	"github.com/jordanotomu/raft98/kv"
	"github.com/jordanotomu/raft98/raft"
	"github.com/jordanotomu/raft98/transport"
)

const usage = `usage:
  raft98 demo   [-addr 127.0.0.1:9898] [-seed N] [-speed 0.025]
  raft98 node   -id N -peers 1=URL,2=URL,3=URL [-data DIR] [-tick 10ms]
  raft98 get    KEY        [-peers ...]
  raft98 put    KEY VALUE  [-peers ...]
  raft98 append KEY VALUE  [-peers ...]
  raft98 delete KEY        [-peers ...]
  raft98 status            [-peers ...]

demo runs five simulated nodes in slow motion and serves a page that shows
them. node runs one real node; start one process per member. The other
commands talk to real nodes, by default the three that 'make cluster' starts.

Run 'raft98 COMMAND -h' for a command's flags.
`

const defaultPeers = "1=http://127.0.0.1:7001,2=http://127.0.0.1:7002,3=http://127.0.0.1:7003"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "demo":
		err = demo(ctx, args)
	case "node":
		err = node(ctx, args)
	case "get", "put", "append", "delete":
		err = clientOp(ctx, kv.OpKind(cmd), args)
	case "status":
		err = status(ctx, args)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "raft98: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "raft98:", err)
		os.Exit(1)
	}
}

func demo(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9898", "address to serve the page on")
	seed := fs.Uint64("seed", uint64(time.Now().UnixNano()), "random seed; the same seed elects the same leaders")
	speed := fs.Float64("speed", 1.0/40, "simulated time per real time, from 0.0025 to 10")
	fs.Parse(args)

	d := dashboard.New(dashboard.Options{Seed: *seed, Speed: *speed})
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	fmt.Printf("raft98 demo: http://%s  (seed %d, Ctrl-C to stop)\n", ln.Addr(), *seed)
	err = serve(ctx, ln, d.Handler())
	<-done
	return err
}

func node(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("node", flag.ExitOnError)
	id := fs.Int("id", 0, "this node's ID")
	peers := fs.String("peers", defaultPeers, "every member, this one included, as ID=URL")
	data := fs.String("data", "", "directory for the log and snapshots (default raft98-data/node-ID)")
	tick := fs.Duration("tick", 10*time.Millisecond, "length of a Raft tick; elections time out after 15 to 30")
	every := fs.Uint64("snapshot-every", 10000, "entries between snapshots")
	fs.Parse(args)

	addrs, err := parsePeers(*peers)
	if err != nil {
		return err
	}
	self, ok := addrs[*id]
	if !ok {
		return fmt.Errorf("-id %d is not in -peers", *id)
	}
	if *data == "" {
		*data = filepath.Join("raft98-data", fmt.Sprintf("node-%d", *id))
	}
	store, err := raft.OpenFileStorage(*data, raft.FileStorageOptions{})
	if err != nil {
		return err
	}
	defer store.Close()

	tr := transport.NewHTTP(*id, addrs)
	srv, err := kv.NewServer(kv.Config{
		ID: *id, Peers: sortedIDs(addrs), Storage: store, Transport: tr,
		ElectionTick: 15, HeartbeatTick: 5, SnapshotEvery: *every,
	}, *tick)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", strings.TrimPrefix(self, "http://"))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/", srv.Handler())
	mux.Handle(transport.Path, transport.Handler(srv.Step))

	tr.Start()
	srv.Start()
	st := srv.Status()
	fmt.Printf("node %d: listening on %s, data in %s (term %d, log through entry %d)\n", *id, self, *data, st.Term, st.LastIndex)
	go report(ctx, srv)
	err = serve(ctx, ln, mux)
	srv.Stop()
	tr.Stop()
	return err
}

// report prints a line whenever the node's role, term or leader changes.
func report(ctx context.Context, srv *kv.Server) {
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	var last raft.Status
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			st := srv.Status()
			if st.Role != last.Role || st.Term != last.Term || st.Leader != last.Leader {
				switch {
				case st.Role == raft.Leader:
					fmt.Printf("node %d: leads term %d\n", st.ID, st.Term)
				case st.Leader == raft.None:
					fmt.Printf("node %d: %s in term %d, knows no leader\n", st.ID, st.RoleName, st.Term)
				default:
					fmt.Printf("node %d: follows node %d in term %d\n", st.ID, st.Leader, st.Term)
				}
			}
			last = st
		}
	}
}

// serve runs an HTTP server until ctx ends.
func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	s := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx }, // ends event streams
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.Shutdown(sctx)
	}()
	if err := s.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func clientOp(ctx context.Context, kind kv.OpKind, args []string) error {
	fs := flag.NewFlagSet(string(kind), flag.ExitOnError)
	peers := fs.String("peers", defaultPeers, "the cluster's members as ID=URL")
	timeout := fs.Duration("timeout", 5*time.Second, "how long to keep trying")
	pos := parseMixed(fs, args)
	want := 1
	if kind == kv.OpPut || kind == kv.OpAppend {
		want = 2
	}
	if len(pos) != want {
		return fmt.Errorf("%s takes %d argument(s), got %d", kind, want, len(pos))
	}
	addrs, err := parsePeers(*peers)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	op := kv.Op{Kind: kind, Key: pos[0]}
	if want == 2 {
		op.Value = pos[1]
	}
	res, err := kv.NewClient(addrs).Do(ctx, op)
	switch {
	case err != nil:
		return err
	case kind == kv.OpGet && !res.Found:
		return fmt.Errorf("%s has no value", op.Key)
	case kind == kv.OpGet:
		fmt.Println(res.Value)
	default:
		fmt.Printf("ok, committed as entry %d\n", res.Index)
	}
	return nil
}

func status(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	peers := fs.String("peers", defaultPeers, "the cluster's members as ID=URL")
	fs.Parse(args)
	addrs, err := parsePeers(*peers)
	if err != nil {
		return err
	}
	fmt.Println("NODE  ROLE       TERM  LEADER  COMMIT  LAST  SNAPSHOT")
	for _, id := range sortedIDs(addrs) {
		st, err := kv.FetchStatus(ctx, addrs[id])
		if err != nil {
			fmt.Printf("%4d  no answer\n", id)
			continue
		}
		fmt.Printf("%4d  %-9s  %4d  %6d  %6d  %4d  %8d\n", id, st.RoleName, st.Term, st.Leader, st.Commit, st.LastIndex, st.SnapIndex)
	}
	return nil
}

// parseMixed parses flags that may come before or after positional arguments.
func parseMixed(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		fs.Parse(args)
		if fs.NArg() == 0 {
			return pos
		}
		pos, args = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
}

func parsePeers(s string) (map[int]string, error) {
	out := map[int]string{}
	for p := range strings.SplitSeq(s, ",") {
		id, url, ok := strings.Cut(strings.TrimSpace(p), "=")
		n, err := strconv.Atoi(id)
		if !ok || err != nil || n < 1 {
			return nil, fmt.Errorf("bad peer %q: want ID=http://host:port", p)
		}
		if !strings.HasPrefix(url, "http://") {
			return nil, fmt.Errorf("bad peer %q: the address must start with http://", p)
		}
		if _, dup := out[n]; dup {
			return nil, fmt.Errorf("node %d is listed twice", n)
		}
		out[n] = strings.TrimRight(url, "/")
	}
	return out, nil
}

func sortedIDs(m map[int]string) []int {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
