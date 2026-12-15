package raft

// Transport carries messages between nodes. Raft itself never calls it: the
// driver takes Ready.Messages and hands each one to Send. Delivery is
// best-effort; Raft tolerates loss, duplication, delay and reordering.
//
// raft98 ships two implementations: sim.Network, a deterministic simulated
// network with seeded loss, delay and partitions, and transport.HTTP, which
// posts JSON over HTTP between separate processes.
type Transport interface {
	// Send queues m for delivery to m.To. It must not block on the network.
	Send(m Message)
}
