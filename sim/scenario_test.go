package sim

import (
	"flag"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanotomu/raft98/lincheck"
)

var (
	flagSeeds     = flag.Int("seeds", 0, "number of random seeds for TestRandomizedFaults (default 64, or 12 with -short)")
	flagFirstSeed = flag.Uint64("first-seed", 1, "first seed for TestRandomizedFaults")
	flagSeed      = flag.Uint64("seed", 0, "replay exactly one seed")
	flagChaosMs   = flag.Int64("chaos-ms", 0, "length of the fault-injection phase per seed (simulated ms)")
)

// TestRandomizedFaults runs many seeded scenarios with crashes, partitions,
// message loss, duplication and reordering, checking Raft's safety
// properties at every step and linearizability of the client history.
//
// A failure prints the seed; replay it with
//
//	go test ./sim -run TestRandomizedFaults -seed N -v
func TestRandomizedFaults(t *testing.T) {
	var seeds []uint64
	switch {
	case *flagSeed != 0:
		seeds = []uint64{*flagSeed}
	default:
		n := *flagSeeds
		if n == 0 {
			n = 64
			if testing.Short() {
				n = 12
			}
		}
		for i := range n {
			seeds = append(seeds, *flagFirstSeed+uint64(i))
		}
	}

	var mu sync.Mutex
	var total Report
	var unknown int
	// The testing package applies -failfast before parallel subtests start,
	// so it has no effect on these. A broken build can take minutes to fail
	// every seed (see scripts/mutants.sh); one is enough.
	failFast := flag.Lookup("test.failfast").Value.String() == "true"
	var failed atomic.Bool
	start := time.Now()
	t.Run("seeds", func(t *testing.T) {
		for _, seed := range seeds {
			t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
				t.Parallel()
				if failFast && failed.Load() {
					t.Skip("another seed has failed")
				}
				rep := Run(Scenario{Seed: seed, ChaosMs: *flagChaosMs, LinCheck: true})
				mu.Lock()
				total.Ops += rep.Ops
				total.SimMs += rep.SimMs
				total.Stats.Messages += rep.Stats.Messages
				total.Stats.Dropped += rep.Stats.Dropped
				total.Stats.Crashes += rep.Stats.Crashes
				total.Stats.Partitions += rep.Stats.Partitions
				total.Stats.Elections += rep.Stats.Elections
				total.Checks.Observations += rep.Checks.Observations
				total.Checks.EntriesApplied += rep.Checks.EntriesApplied
				if rep.Lin == lincheck.Unknown {
					unknown++
				}
				mu.Unlock()
				if !rep.OK {
					failed.Store(true)
					t.Fatalf("seed %d FAILED (%s)\n%s\n\nlast events:\n%s\n\nreplay: go test ./sim -run TestRandomizedFaults -seed %d -v",
						seed, rep.Params, rep.Failure, strings.Join(tail(rep.Trace, 40), "\n"), seed)
				}
				if *flagSeed != 0 {
					t.Logf("seed %d OK: %s\n%d ops, %+v\n%+v", seed, rep.Params, rep.Ops, rep.Stats, rep.Checks)
				}
			})
		}
	})
	t.Logf("%d seeds in %v: %d simulated seconds, %d client ops, %d messages (%d dropped), %d crashes, %d partitions, %d elections, %d node-state safety checks, %d applies checked, %d histories inconclusive",
		len(seeds), time.Since(start).Round(time.Millisecond), total.SimMs/1000, total.Ops,
		total.Stats.Messages, total.Stats.Dropped, total.Stats.Crashes, total.Stats.Partitions,
		total.Stats.Elections, total.Checks.Observations, total.Checks.EntriesApplied, unknown)
}

func tail(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// The same seed must produce the same run, or failures could not be replayed.
func TestDeterministicReplay(t *testing.T) {
	for _, seed := range []uint64{7, 42} {
		a := Run(Scenario{Seed: seed, ChaosMs: 3000})
		b := Run(Scenario{Seed: seed, ChaosMs: 3000})
		if a.Stats != b.Stats || a.Ops != b.Ops || a.Attempts != b.Attempts || strings.Join(a.Trace, "\n") != strings.Join(b.Trace, "\n") {
			t.Fatalf("seed %d is not deterministic:\n%+v\n%+v", seed, a.Stats, b.Stats)
		}
	}
}
