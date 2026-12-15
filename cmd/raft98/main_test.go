package main

import (
	"flag"
	"io"
	"slices"
	"testing"
)

func TestParsePeers(t *testing.T) {
	got, err := parsePeers("1=http://127.0.0.1:7001, 2=http://127.0.0.1:7002/")
	if err != nil || len(got) != 2 || got[2] != "http://127.0.0.1:7002" {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "1", "x=http://a", "0=http://a", "1=127.0.0.1:7001", "1=http://a,1=http://b"} {
		if _, err := parsePeers(bad); err == nil {
			t.Errorf("parsePeers(%q) was accepted", bad)
		}
	}
}

func TestFlagsMayFollowArguments(t *testing.T) {
	fs := flag.NewFlagSet("put", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	peers := fs.String("peers", "", "")
	pos := parseMixed(fs, []string{"color", "-peers", "x", "teal"})
	if *peers != "x" || !slices.Equal(pos, []string{"color", "teal"}) {
		t.Fatalf("peers %q, positional %v", *peers, pos)
	}
	// Values that start with a dash need the usual "--".
	fs = flag.NewFlagSet("put", flag.ContinueOnError)
	if pos := parseMixed(fs, []string{"k", "--", "-blue"}); !slices.Equal(pos, []string{"k", "-blue"}) {
		t.Fatalf("positional %v", pos)
	}
}
