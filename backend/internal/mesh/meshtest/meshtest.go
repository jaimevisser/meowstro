// Package meshtest is a test network for mesh.Client: every node's client dials through a Net (core.Config.MeshDialer
// = net.Dialer(name)), which knows which listen address belongs to which node and can block pairs of nodes. A blocked
// dial fails like a refused connection, before anything is written.
//
// A Net holds no process-wide state: nodes of parallel tests can share one Net (each node has its own address), and
// blocking a pair only affects those two nodes.
package meshtest

import (
	"context"
	"fmt"
	"net"
	"sync"
)

// Net is the reachability matrix of the nodes of a test.
type Net struct {
	mu      sync.Mutex
	hosts   map[string]string // listen address ("127.0.0.1:port") → node name
	blocked map[[2]string]bool
	conns   map[*conn]bool // open connections, so Block can cut the ones between a blocked pair
	dialer  net.Dialer
}

// New makes an empty network; every pair can reach each other until blocked.
func New() *Net {
	return &Net{hosts: map[string]string{}, blocked: map[[2]string]bool{}, conns: map[*conn]bool{}}
}

// Host says that addr (host:port, as in the node's URL) is where node name listens.
func (n *Net) Host(name, addr string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.hosts[addr] = name
}

// Block makes a and b unable to dial each other (both ways) until Unblock, and cuts the connections open between
// them (a kept-alive connection would otherwise carry on as if the link were still there).
func (n *Net) Block(a, b string) {
	n.mu.Lock()
	n.blocked[[2]string{a, b}], n.blocked[[2]string{b, a}] = true, true
	var cut []*conn
	for c := range n.conns {
		if c.from == a && c.to == b || c.from == b && c.to == a {
			cut = append(cut, c)
		}
	}
	n.mu.Unlock()
	for _, c := range cut {
		c.Close()
	}
}

// Unblock undoes Block.
func (n *Net) Unblock(a, b string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.blocked, [2]string{a, b})
	delete(n.blocked, [2]string{b, a})
}

// Dialer is node from's dialer (a mesh.Dialer).
func (n *Net) Dialer(from string) *Dialer { return &Dialer{net: n, from: from} }

// Dialer dials on behalf of one node.
type Dialer struct {
	net  *Net
	from string
}

// DialContext connects to addr unless the node listening there is blocked for this dialer's node. Addresses no node
// listens on are dialled as usual.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d.net.mu.Lock()
	to, known := d.net.hosts[addr]
	blocked := known && d.net.blocked[[2]string{d.from, to}]
	d.net.mu.Unlock()
	if blocked {
		return nil, &net.OpError{Op: "dial", Net: network, Err: fmt.Errorf("meshtest: %s cannot reach %s (blocked)", d.from, to)}
	}
	nc, err := d.net.dialer.DialContext(ctx, network, addr)
	if err != nil || !known {
		return nc, err
	}
	c := &conn{Conn: nc, net: d.net, from: d.from, to: to}
	d.net.mu.Lock()
	d.net.conns[c] = true
	blocked = d.net.blocked[[2]string{d.from, to}] // Block ran while we dialled: it could not cut this one
	d.net.mu.Unlock()
	if blocked {
		c.Close()
		return nil, &net.OpError{Op: "dial", Net: network, Err: fmt.Errorf("meshtest: %s cannot reach %s (blocked)", d.from, to)}
	}
	return c, nil
}

// conn is a connection between two known nodes; closing it forgets it.
type conn struct {
	net.Conn
	net      *Net
	from, to string
}

func (c *conn) Close() error {
	c.net.mu.Lock()
	delete(c.net.conns, c)
	c.net.mu.Unlock()
	return c.Conn.Close()
}
