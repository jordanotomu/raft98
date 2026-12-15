package dashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jordanotomu/raft98/kv"
)

// call runs one of the dashboard's commands the way the browser would, but
// directly on a Demo that has no Run goroutine, so tests control the clock.
func call(t *testing.T, d *Demo, name string, a args) any {
	t.Helper()
	v, err := commands[name](d, a)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// advance moves the simulation on, in frame-sized slices.
func advance(d *Demo, ms int) {
	for range ms / 5 {
		d.now += 5
		d.c.RunUntil(int64(d.now))
		d.publish()
	}
}

func until(t *testing.T, d *Demo, what string, ok func() bool) {
	t.Helper()
	for range 2000 {
		if ok() {
			return
		}
		advance(d, 5)
	}
	t.Fatalf("after 10 simulated seconds: no %s\n%s", what, eventText(d))
}

func eventText(d *Demo) string {
	var b strings.Builder
	for _, e := range d.events {
		fmt.Fprintf(&b, "%6d %-9s %s\n", e.At, e.Kind, e.Text)
	}
	return b.String()
}

func TestKillTheLeader(t *testing.T) {
	d := New(Options{Seed: 1})
	until(t, d, "leader", func() bool { return d.c.Leader() != 0 })
	old := d.c.Leader()
	call(t, d, "crash", args{Node: old})
	if v := d.views()[old-1]; v.Up || v.Term == 0 || v.LastIndex == 0 {
		t.Fatalf("a crashed node should show what is on its disk: %+v", v)
	}
	until(t, d, "new leader", func() bool { l := d.c.Leader(); return l != 0 && l != old })
	call(t, d, "restart", args{Node: old})
	until(t, d, "return to the fold", func() bool {
		v := d.views()
		return v[old-1].Up && v[old-1].Commit == v[d.c.Leader()-1].Commit
	})
	for _, want := range []string{"crashes", "stands for election", "is the leader for term", "elected by nodes", "restarts"} {
		if !strings.Contains(eventText(d), want) {
			t.Errorf("event log never says %q", want)
		}
	}
}

func TestIsolatedLeaderCannotCommit(t *testing.T) {
	for seed := range uint64(40) {
		d := New(Options{Seed: seed})
		call(t, d, "autowrite", args{On: false})
		until(t, d, "leader", func() bool { l := d.c.Leader(); return l != 0 && d.views()[l-1].Commit > 0 })
		advance(d, 60)
		old := d.c.Leader()
		sides := []int{1, 1, 1, 1, 1}
		sides[old-1], sides[old%5] = 0, 0
		call(t, d, "partition", args{Sides: sides})
		call(t, d, "op", args{Node: old, Op: kv.Op{Kind: kv.OpPut, Key: "color", Value: "red"}})
		until(t, d, "leader on the majority side", func() bool { l := d.c.Leader(); return l != 0 && l != old })
		next := d.c.Leader()
		if sides[next-1] != 1 {
			t.Fatalf("seed %d: node %d leads from the minority", seed, next)
		}
		until(t, d, "commit in the new term", func() bool { v := d.views()[next-1]; return v.Commit == v.LastIndex })
		call(t, d, "op", args{Node: next, Op: kv.Op{Kind: kv.OpPut, Key: "color", Value: "blue"}})
		until(t, d, "answers", func() bool { return d.ops[0].done && d.ops[1].done })
		if d.ops[0].view.State != OpUnknown || d.ops[1].view.State != OpDone {
			t.Fatalf("seed %d: minority write %+v, majority write %+v", seed, d.ops[0].view, d.ops[1].view)
		}
		call(t, d, "heal", args{})
		until(t, d, "one history", func() bool {
			for _, n := range d.c.Nodes() {
				if n.Replica.Store().Data["color"] != "blue" {
					return false
				}
			}
			return true
		})
		if !strings.Contains(eventText(d), "throws away") {
			t.Fatalf("seed %d: event log does not mention the discarded write\n%s", seed, eventText(d))
		}
	}
}

func TestFallBehindTheSnapshot(t *testing.T) {
	d := New(Options{Seed: 3})
	until(t, d, "leader", func() bool { return d.c.Leader() != 0 })
	victim := d.c.Leader()%5 + 1
	call(t, d, "crash", args{Node: victim})
	have := d.views()[victim-1].LastIndex
	until(t, d, "compaction past the crashed node", func() bool { return d.views()[d.c.Leader()-1].SnapIndex > have })
	call(t, d, "restart", args{Node: victim})
	until(t, d, "snapshot", func() bool { return strings.Contains(eventText(d), "It loads a snapshot") })
	until(t, d, "catch-up", func() bool {
		v := d.views()
		return v[victim-1].Commit == v[d.c.Leader()-1].Commit
	})
}

func TestClientFollowsLeader(t *testing.T) {
	d := New(Options{Seed: 4})
	until(t, d, "leader", func() bool { return d.c.Leader() != 0 })
	d.client.leader = d.c.Leader()%5 + 1 // a stale guess
	call(t, d, "op", args{Op: kv.Op{Kind: kv.OpPut, Key: "k", Value: "v"}})
	until(t, d, "commit", func() bool { return d.ops[0].done })
	call(t, d, "op", args{Op: kv.Op{Kind: kv.OpGet, Key: "k"}})
	until(t, d, "answer", func() bool { return d.ops[1].done })
	if v := d.ops[1].view; v.State != OpDone || v.Detail != "k is v." {
		t.Fatalf("get: %+v", v)
	}
	follower := d.c.Leader()%5 + 1
	call(t, d, "op", args{Node: follower, Op: kv.Op{Kind: kv.OpGet, Key: "k"}})
	until(t, d, "refusal", func() bool { return d.ops[2].done })
	if v := d.ops[2].view; v.State != OpRefused {
		t.Fatalf("a follower answered a read: %+v", v)
	}
}

func TestCommandsRejectBadInput(t *testing.T) {
	d := New(Options{Seed: 1})
	for _, tc := range []struct {
		cmd string
		a   args
	}{
		{"crash", args{Node: 0}},
		{"restart", args{Node: 6}},
		{"partition", args{Sides: []int{0, 0, 0, 0, 0}}},
		{"partition", args{Sides: []int{0, 1}}},
		{"partition", args{Sides: []int{0, 1, 2, 0, 0}}},
		{"speed", args{Value: 0}},
		{"speed", args{Value: 1000}},
		{"loss", args{Value: -1}},
		{"op", args{Op: kv.Op{Kind: "drop tables", Key: "k"}}},
		{"op", args{Op: kv.Op{Kind: kv.OpPut}}},
		{"op", args{Op: kv.Op{Kind: kv.OpPut, Key: strings.Repeat("k", 17)}}},
		{"op", args{Op: kv.Op{Kind: kv.OpPut, Key: "a\nb"}}},
		{"op", args{Node: 9, Op: kv.Op{Kind: kv.OpGet, Key: "k"}}},
	} {
		if _, err := commands[tc.cmd](d, tc.a); err == nil {
			t.Errorf("%s %+v was accepted", tc.cmd, tc.a)
		}
	}
}

func TestStepAlwaysShowsSomething(t *testing.T) {
	d := New(Options{Seed: 1})
	for range 500 {
		before := d.c.Stats
		msgs := len(d.msgs) + d.hidden
		call(t, d, "step", args{})
		if d.c.Stats.Messages == before.Messages && d.c.Stats.Delivered == before.Delivered &&
			d.c.Stats.Dropped == before.Dropped && len(d.msgs)+d.hidden == msgs {
			t.Fatal("a step with nothing to see")
		}
	}
	if d.running {
		t.Fatal("stepping should leave the simulation paused")
	}
}

// ---------------------------------------------------------------------------
// Over HTTP

func serveDemo(t *testing.T, speed float64) *httptest.Server {
	t.Helper()
	d := New(Options{Seed: 1, Speed: speed})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	srv := httptest.NewServer(d.Handler())
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); cancel(); <-done })
	return srv
}

func post(t *testing.T, srv *httptest.Server, cmd string, a any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(a)
	resp, err := http.Post(srv.URL+"/api/"+cmd, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	out.ReadFrom(resp.Body)
	return resp.StatusCode, out.String()
}

func watch(t *testing.T, srv *httptest.Server) func() Frame {
	t.Helper()
	resp, err := http.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 4<<20)
	return func() Frame {
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var f Frame
				if err := json.Unmarshal([]byte(data), &f); err != nil {
					t.Fatal(err)
				}
				return f
			}
		}
		t.Fatal("stream ended")
		return Frame{}
	}
}

func TestEventStream(t *testing.T) {
	srv := serveDemo(t, 1)
	a, b := watch(t, srv), watch(t, srv)
	for _, next := range []func() Frame{a, b} {
		f := next()
		if !f.Full || len(f.Nodes) != 5 || f.Timing == nil {
			t.Fatalf("first frame must be complete: %+v", f)
		}
		last, msgs := f.T, 0
		for range 40 {
			f = next()
			if f.Full {
				t.Fatal("a browser that keeps up got a second full frame")
			}
			if f.T < last {
				t.Fatalf("time ran backwards: %v after %v", f.T, last)
			}
			last, msgs = f.T, msgs+len(f.Msgs)
		}
		if msgs == 0 {
			t.Fatal("no messages in 2 seconds at real-time speed")
		}
	}
	if code, body := post(t, srv, "crash", args{Node: 9}); code != 400 || !strings.Contains(body, "no node 9") {
		t.Fatalf("crash 9: %d %s", code, body)
	}
	if code, _ := post(t, srv, "crash", args{Node: 2}); code != 200 {
		t.Fatal("crash 2 failed")
	}
	for f := a(); f.Nodes[1].Up; f = a() {
	}
	resp, err := http.Get(srv.URL + "/api/node/2")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var det Detail
	if err := json.NewDecoder(resp.Body).Decode(&det); err != nil || det.ID != 2 || det.Up {
		t.Fatalf("detail %+v, %v", det, err)
	}
}

func TestOtherSitesCannotPressButtons(t *testing.T) {
	srv := serveDemo(t, 1)
	req, _ := http.NewRequest("POST", srv.URL+"/api/crash", strings.NewReader(`{"node":1}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// A browser that stops reading must not slow the simulation or pile up
// frames, and must get a complete picture when it comes back.
func TestStalledBrowserDoesNotHoldUpOthers(t *testing.T) {
	d := New(Options{Seed: 1, Speed: MaxSpeed})
	stalled := &subscriber{frames: make(chan []byte, queueLen), behind: true}
	live := &subscriber{frames: make(chan []byte, queueLen), behind: true}
	d.subs[stalled], d.subs[live] = struct{}{}, struct{}{}
	start := time.Now()
	for range 2000 {
		advance(d, 5)
		<-live.frames
	}
	if live.dropped != 0 || live.behind {
		t.Fatalf("the live browser missed %d frames", live.dropped)
	}
	if stalled.dropped != 2000-queueLen || len(stalled.frames) != queueLen {
		t.Fatalf("dropped %d, queued %d", stalled.dropped, len(stalled.frames))
	}
	for len(stalled.frames) > 0 {
		<-stalled.frames
	}
	advance(d, 5)
	if b := <-stalled.frames; !bytes.Contains(b, []byte(`"full":true`)) {
		t.Fatalf("no full frame after falling behind: %.80s", b)
	}
	t.Logf("10 simulated seconds with a stalled browser took %v", time.Since(start).Round(time.Millisecond))
}

// Twenty simulated minutes of traffic, faults and browsers must leave the
// heap where it started. (scripts/soak.sh measures the real process.)
func TestMemoryIsBounded(t *testing.T) {
	d := New(Options{Seed: 1})
	sub := &subscriber{frames: make(chan []byte, queueLen), behind: true}
	d.subs[sub] = struct{}{}
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	run := func(seconds int) {
		for i := range seconds {
			if i%10 == 3 {
				d.c.Crash(i/10%5 + 1)
			}
			if i%10 == 6 {
				d.c.Restart(i/10%5 + 1)
			}
			d.client.submit(kv.Op{Kind: kv.OpPut, Key: "user", Value: fmt.Sprint(i)}, i%6)
			for range 2 {
				d.now += 500
				d.c.RunUntil(int64(d.now))
				d.publish()
				<-sub.frames
			}
		}
	}
	run(120)
	before := heap()
	run(1200)
	after := heap()
	runtime.KeepAlive(d)
	t.Logf("heap %d KB after 2 simulated minutes, %d KB after 22", before>>10, after>>10)
	if after > before+2<<20 {
		t.Fatalf("heap grew from %d to %d bytes", before, after)
	}
	if n := len(d.client.sessions); n > maxPending {
		t.Fatalf("%d client sessions", n)
	}
}
