SHELL := /bin/bash
.PHONY: demo cluster build test race sweep mutants soak e2e shots fmt clean

demo:            ## the slow-motion cluster, at http://127.0.0.1:9898
	go run ./cmd/raft98 demo

build:
	go build -o bin/raft98 ./cmd/raft98

cluster: build   ## three real nodes on ports 7001 to 7003; Ctrl-C stops them
	@trap 'trap - INT TERM; kill 0' INT TERM; for i in 1 2 3; do bin/raft98 node -id $$i & done; wait

test:
	go vet ./... && go test ./...

race:
	go test -race ./...

sweep:           ## 2,000 seeds of fault injection
	@set -o pipefail; go test ./sim -run TestRandomizedFaults -seeds 2000 -v | grep -v 'seed=\|^==='

mutants:         ## inject known bugs and check that the tests notice
	scripts/mutants.sh

soak:            ## ten minutes at full speed, watching memory
	scripts/soak.sh 10

e2e:             ## browser tests; needs Chrome, and npm install in e2e first
	cd e2e && npx playwright test

shots: build     ## regenerate the GIF and screenshots in docs/img; needs Chrome and ffmpeg
	cd e2e && node shots.mjs

fmt:
	gofmt -w .

clean:
	rm -rf bin raft98-data
