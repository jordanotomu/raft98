package lincheck

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

func op(client int, kind, key, val string, out KVOutput, call, ret int64) KVOp {
	return KVOp{Client: client, Input: KVInput{Kind: kind, Key: key, Value: val}, Output: out, Call: call, Return: ret}
}

func found(v string) KVOutput { return KVOutput{Value: v, Found: true} }

var missing = KVOutput{}

func TestKnownHistories(t *testing.T) {
	cases := []struct {
		name string
		h    []KVOp
		want Verdict
	}{
		{"sequential put then get", []KVOp{
			op(1, "put", "x", "1", missing, 0, 10),
			op(2, "get", "x", "", found("1"), 20, 30),
		}, Ok},
		{"stale read after write completed", []KVOp{
			op(1, "put", "x", "1", missing, 0, 10),
			op(2, "get", "x", "", missing, 20, 30),
		}, Illegal},
		{"concurrent get may see either", []KVOp{
			op(1, "put", "x", "1", missing, 0, 30),
			op(2, "get", "x", "", missing, 10, 20),
			op(3, "get", "x", "", found("1"), 12, 22),
		}, Ok},
		{"reads cannot go back in time", []KVOp{
			op(1, "put", "x", "1", missing, 0, 100),
			op(2, "get", "x", "", found("1"), 10, 20),
			op(3, "get", "x", "", missing, 30, 40),
		}, Illegal},
		{"append applied twice is caught", []KVOp{
			op(1, "append", "x", "a", missing, 0, 10),
			op(2, "get", "x", "", found("aa"), 20, 30),
		}, Illegal},
		{"concurrent appends in either order", []KVOp{
			op(1, "append", "x", "a", missing, 0, 50),
			op(2, "append", "x", "b", missing, 0, 50),
			op(3, "get", "x", "", found("ba"), 60, 70),
		}, Ok},
		{"delete", []KVOp{
			op(1, "put", "x", "1", missing, 0, 10),
			op(1, "delete", "x", "", missing, 20, 30),
			op(2, "get", "x", "", missing, 40, 50),
		}, Ok},
		{"independent keys", []KVOp{
			op(1, "put", "x", "1", missing, 0, 10),
			op(2, "put", "y", "2", missing, 0, 10),
			op(3, "get", "y", "", found("1"), 20, 30),
		}, Illegal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckKV(tc.h, 0).Verdict; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// bruteForce checks linearizability by trying every permutation that
// respects real-time order. Exponential; only for tiny histories.
func bruteForce(h []KVOp) bool {
	n := len(h)
	used := make([]bool, n)
	var rec func(s kvState, done int) bool
	rec = func(s kvState, done int) bool {
		if done == n {
			return true
		}
		for i := range n {
			if used[i] {
				continue
			}
			// i can go next only if no unused op returned before i was called.
			ok := true
			for j := range n {
				if !used[j] && j != i && h[j].Return < h[i].Call {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			legal, next := KVModel.Step(s, h[i].Input, h[i].Output)
			if !legal {
				continue
			}
			used[i] = true
			if rec(next, done+1) {
				used[i] = false
				return true
			}
			used[i] = false
		}
		return false
	}
	return rec(kvState{}, 0)
}

// The checker must agree with brute force on thousands of random small
// single-key histories, both linearizable and not.
func TestAgreesWithBruteForce(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	kinds := []string{"get", "put", "append", "delete"}
	var legal, illegal int
	for iter := range 4000 {
		n := 1 + rng.IntN(7)
		var h []KVOp
		for i := range n {
			call := rng.Int64N(20)
			ret := call + 1 + rng.Int64N(8)
			k := kinds[rng.IntN(len(kinds))]
			o := op(i, k, "x", fmt.Sprint(rng.IntN(3)), missing, call, ret)
			if k == "get" {
				if rng.IntN(3) > 0 {
					o.Output = found([]string{"0", "1", "2", "00", "01", "10"}[rng.IntN(6)])
				}
			}
			h = append(h, o)
		}
		want := bruteForce(h)
		got := CheckKV(h, 0).Verdict == Ok
		if got != want {
			t.Fatalf("iteration %d: checker says %v, brute force says %v for %+v", iter, got, want, h)
		}
		if want {
			legal++
		} else {
			illegal++
		}
	}
	if legal < 500 || illegal < 500 {
		t.Fatalf("unbalanced corpus: %d legal, %d illegal", legal, illegal)
	}
}

func TestBudgetGivesUnknown(t *testing.T) {
	var h []KVOp
	for i := range 30 {
		h = append(h, op(i, "append", "x", fmt.Sprint(i), missing, 0, 100))
	}
	h = append(h, op(99, "get", "x", "", found("nope"), 200, 300))
	if v := CheckKV(h, 50).Verdict; v != Unknown {
		t.Fatalf("verdict %v, want Unknown", v)
	}
}
