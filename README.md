# raft98

Five copies of a small database, kept in agreement while you crash them, shown
as a Windows 98 desktop.

![One node is cut off with the leader and a write there goes nowhere. The other three elect a new leader and carry on.](docs/img/cut-the-leader-off.gif)

[Raft](https://raft.github.io) is how a group of computers agrees on one list
of changes, so that losing a few of them loses nothing.

## Try it

You need [Go](https://go.dev/dl/) 1.27 or later.

```
git clone https://github.com/jordanotomu/raft98
cd raft98
go run ./cmd/raft98 demo
```

Open http://127.0.0.1:9898 and pick something from "Try this". It works on a
phone-sized screen too.

## What is interesting about it

- Crash a node, split the network, or step through one message at a time.
- The page shows the real code at work, slowed down. Nothing is scripted.
- The same code runs as separate processes that survive `kill -9`.
- It is tested with thousands of random crashes and network failures, which you
  can [repeat](docs/TESTING.md).
- Plain Go, with no dependencies.

## More

- [Run real nodes](docs/RUNNING.md): commands, HTTP and Go
- [How it is tested](docs/TESTING.md): results, and how to get them yourself
- [Architecture](docs/ARCHITECTURE.md): decisions, trade-offs and limits
- [Design](docs/DESIGN.md): how the desktop is put together

MIT licensed. Window controls and the font are from
[98.css](https://github.com/jdan/98.css). Not affiliated with Microsoft.
