#!/usr/bin/env bash
# Mutation testing: inject known Raft bugs one at a time into a scratch copy
# of the repo and check that the test suite catches each one. A test suite
# that passes on buggy code proves nothing.
#
# Each mutant is run against two layers separately so the report shows what
# each layer is worth on its own:
#   unit        go test ./raft ./kv            (targeted, hand-written cases)
#   randomized  go test ./sim -seeds N         (fault injection + checkers)
#
# usage: scripts/mutants.sh [seeds]   (default 2000)
set -euo pipefail
SEEDS=${1:-2000}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# name | file | perl substitution (applied with -0pe, so it can span lines)
MUTANTS=(
  'commit-old-term-by-counting|raft/raft.go|s/if t, _ := r\.log\.term\(n\); t == r\.term \{/if true {/'
  'vote-ignores-log-freshness|raft/raft.go|s/grant := canVote && upToDate && /grant := canVote \&\& (upToDate || true) \&\& /'
  'vote-not-persisted|raft/raft.go|s/r\.vote = m\.From\n\t\tr\.persistHardState\(\)/r.vote = m.From/'
  'stale-term-messages-accepted|raft/raft.go|s/\t\t\}\n\t\treturn\n\t\}\n\n\tswitch m\.Type/\t\t}\n\t}\n\n\tswitch m.Type/'
  'follower-commit-past-verified-prefix|raft/raft.go|s/if c := min\(m\.LeaderCommit, lastNew\); c > r\.commit \{/if c := min(m.LeaderCommit, r.log.lastIndex()); c > r.commit {/'
  'no-conflict-truncation|raft/raft.go|s/r\.log\.truncateFrom\(e\.Index\)\n\t\tr\.log\.append\(ents\[i:\]\.\.\.\)/if e.Index > r.log.lastIndex() { r.log.append(ents[i:]...) }/'
  'read-without-leadership-check|raft/raft.go|s/if r\.quorum\(\) == 1 \{\n\t\tr\.readStates/if true {\n\t\tr.readStates/'
  'quorum-is-half|raft/raft.go|s/return len\(r\.peers\)\/2 \+ 1/return max(1, len(r.peers)\/2)/'
  'interrupted-snapshot-leaves-stale-wal|raft/filestorage.go|s/return s\.rewriteWAL\(s\.state\.Entries\)/return nil/'
  'no-exactly-once-dedup|kv/store.go|s/ok && op\.Seq <= sess\.Seq/ok \&\& false/'
  'snapshot-drops-sessions|kv/store.go|s/Sessions map\[uint64\]session `json:"sessions"`/Sessions map[uint64]session `json:"-"`/'
)

verdict() { # dir pkgs... -> prints caught/missed and first interesting line
  local out="$WORK/out.txt"
  if (cd "$WORK/repo" && go test -count=1 -failfast "$@" >"$out" 2>&1); then
    echo "missed"
  else
    echo "CAUGHT"
  fi
}

printf '%-38s %-8s %-10s %s\n' MUTANT UNIT RANDOMIZED "RANDOMIZED FAILURE"
both=0; any=0
for m in "${MUTANTS[@]}"; do
  IFS='|' read -r name file expr <<<"$m"
  rm -rf "$WORK/repo" && mkdir -p "$WORK/repo"
  (cd "$ROOT" && git ls-files -z | xargs -0 -I{} rsync -R {} "$WORK/repo/") >/dev/null
  before=$(shasum "$WORK/repo/$file")
  perl -0pi -e "$expr" "$WORK/repo/$file"
  if [[ "$(shasum "$WORK/repo/$file")" == "$before" ]]; then
    echo "SKIP $name: pattern did not match; update scripts/mutants.sh"; continue
  fi
  if ! (cd "$WORK/repo" && go vet ./... >/dev/null 2>&1); then
    echo "INVALID $name: mutant does not compile"; continue
  fi
  u=$(verdict ./raft ./kv)
  r=$(verdict ./sim -run TestRandomizedFaults -seeds "$SEEDS")
  why=""
  if [[ $r == CAUGHT ]]; then
    why=$(grep -m1 -A1 "FAILED (" "$WORK/out.txt" | tail -1 | sed "s/^ *//" | cut -c1-90 || true)
  fi
  printf '%-38s %-8s %-10s %s\n' "$name" "$u" "$r" "$why"
  [[ $u == CAUGHT || $r == CAUGHT ]] && any=$((any+1))
  [[ $r == CAUGHT ]] && both=$((both+1))
done
echo
echo "caught by the full suite: $any/${#MUTANTS[@]}; by randomized testing alone ($SEEDS seeds): $both/${#MUTANTS[@]}"
[[ $any -eq ${#MUTANTS[@]} ]]
