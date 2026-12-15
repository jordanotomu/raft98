# Running it

## The demo

```
go run ./cmd/raft98 demo
```

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:9898` | where to serve the page |
| `-speed` | `0.025` | simulated time per real time, 0.0025 to 10 |
| `-seed` | random | the same seed elects the same leaders |

Everyone who opens the page sees, and controls, the same cluster.

## Real nodes

`make cluster` starts three processes on ports 7001 to 7003. Their logs are in
`raft98-data`. In another terminal:

```
$ bin/raft98 put color teal
ok, committed as entry 2
$ bin/raft98 get color
teal
$ bin/raft98 status
NODE  ROLE       TERM  LEADER  COMMIT  LAST  SNAPSHOT
   1  follower      1       3       2     2         0
   2  follower      1       3       2     2         0
   3  leader        1       3       2     2         0
```

Kill the leader with `kill -9` and write again. The client finds the new one.

To start nodes yourself, give each the whole list:

```
raft98 node -id 1 -peers 1=http://127.0.0.1:7001,2=http://127.0.0.1:7002,3=http://127.0.0.1:7003
```

`get`, `put`, `append`, `delete` and `status` take the same `-peers` list. Put
`--` before a value that starts with a dash. Nodes do not authenticate each
other, so keep them on a network you trust.

## HTTP

```
curl -X PUT -d teal http://127.0.0.1:7001/kv/color
curl http://127.0.0.1:7001/kv/color
curl -X DELETE http://127.0.0.1:7001/kv/color
curl http://127.0.0.1:7001/status
```

| Status | Meaning |
|---|---|
| 200 | done |
| 421 | this node is not the leader; `leader` in the answer says who is |
| 503 | no answer in time; the write may or may not have happened |

## From Go

```go
c := kv.NewClient(map[int]string{
	1: "http://127.0.0.1:7001",
	2: "http://127.0.0.1:7002",
	3: "http://127.0.0.1:7003",
})
err := c.Put(ctx, "color", "teal")
```

`Put` retries until it succeeds or `ctx` ends, and is applied once however
often it was sent.
