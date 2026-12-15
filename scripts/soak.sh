#!/usr/bin/env bash
# Runs the demo at its highest speed (10 times real time) with two browsers'
# worth of event streams attached and a fault every few seconds, and samples
# the process's memory. Memory must level off, and simulated time must keep
# ten times the pace of the clock on the wall.
#
# usage: scripts/soak.sh [minutes]   (default 10)
set -euo pipefail
MINUTES=${1:-10}
ADDR=127.0.0.1:9797
cd "$(dirname "$0")/.."
WORK=$(mktemp -d)
go build -o "$WORK/raft98" ./cmd/raft98
"$WORK/raft98" demo -addr $ADDR -seed 1 -speed 10 >/dev/null &
PID=$!
trap 'kill $PID 2>/dev/null; wait 2>/dev/null; rm -rf "$WORK"' EXIT
sleep 1
post() { curl -s -o /dev/null -H 'Content-Type: application/json' -d "$2" "http://$ADDR/api/$1"; }
now() { curl -sN --max-time 1 "http://$ADDR/events" 2>/dev/null | grep -o '"t":[0-9]*' | head -1 | cut -d: -f2 || true; }
curl -sN "http://$ADDR/events" >/dev/null &
curl -sN "http://$ADDR/events" >/dev/null &

printf '%6s %10s %18s %12s\n' MINUTE RSS_MB SIMULATED_SECONDS PACE
start=$(date +%s); t0=$(now); peak=0
for ((i = 0; i <= MINUTES * 60; i += 5)); do
  node=$((i / 5 % 5 + 1))
  post crash "{\"node\":$node}"
  sleep 1
  post restart "{\"node\":$node}"
  if ((i % 30 == 10)); then post partition '{"sides":[0,0,1,1,1]}'; sleep 1; post heal '{}'; fi
  rss=$(ps -o rss= -p $PID | tr -d ' '); ((rss > peak)) && peak=$rss
  if ((i % 60 == 0)); then
    wall=$(($(date +%s) - start)); t=$(now)
    awk -v m=$((i / 60)) -v r="$rss" -v t="$t" -v t0="$t0" -v w="$wall" \
      'BEGIN { printf "%6d %10.1f %18d %11.1fx\n", m, r / 1024, (t - t0) / 1000, w ? (t - t0) / 1000 / w : 0 }'
  fi
  next=$((start + i + 5)); while (($(date +%s) < next)); do sleep 0.2; done
done
awk -v p=$peak 'BEGIN { printf "peak RSS %.1f MB\n", p / 1024 }'
