//go:build integration

package integration

import (
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// faultProxy is a loopback TCP proxy in front of a server that can cut connections: the way a
// flaky Wi-Fi, a NAT timeout or a server restart looks to the engine, without restarting
// containers (the in-memory GreenMail would lose its mail).
type faultProxy struct {
	ln       net.Listener
	upstream string

	mu    sync.Mutex
	armed *connPlan // applies to every new connection until one of them is cut
	down  bool      // accept and close at once (server unreachable)
	conns map[net.Conn]struct{}

	accepted atomic.Int64
	cut      atomic.Int64
}

// connPlan says when one connection breaks. Zero values mean "never".
type connPlan struct {
	// downBytes: close after the server sent this many bytes to the client.
	downBytes int64
	// upBytes: close after the client sent this many bytes to the server.
	upBytes int64
}

func newFaultProxy(t *testing.T, upstream string) *faultProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &faultProxy{ln: ln, upstream: upstream, conns: map[net.Conn]struct{}{}}
	go p.serve()
	t.Cleanup(p.close)
	return p
}

func (p *faultProxy) addr() string { return p.ln.Addr().String() }

func (p *faultProxy) port() int {
	_, ps, _ := net.SplitHostPort(p.addr())
	n, _ := strconv.Atoi(ps)
	return n
}

// arm makes connections break as plan says, counted from now, until the first cut happens: open ones
// too, as the engine keeps and reuses them, and may use several before the one that carries the data.
func (p *faultProxy) arm(plan connPlan) {
	p.mu.Lock()
	p.armed = &plan
	p.mu.Unlock()
}

func (p *faultProxy) disarm() {
	p.mu.Lock()
	p.armed = nil
	p.mu.Unlock()
}

func (p *faultProxy) setDown(down bool) {
	p.mu.Lock()
	p.down = down
	var open []net.Conn
	if down {
		for c := range p.conns {
			open = append(open, c)
		}
	}
	p.mu.Unlock()
	for _, c := range open {
		_ = c.Close()
	}
}

func (p *faultProxy) close() {
	_ = p.ln.Close()
	p.setDown(true)
}

func (p *faultProxy) track(c net.Conn, on bool) {
	p.mu.Lock()
	if on {
		p.conns[c] = struct{}{}
	} else {
		delete(p.conns, c)
	}
	p.mu.Unlock()
}

func (p *faultProxy) serve() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.accepted.Add(1)
		p.mu.Lock()
		down := p.down
		p.mu.Unlock()
		if down {
			p.cut.Add(1)
			_ = client.Close()
			continue
		}
		go p.handle(client)
	}
}

func (p *faultProxy) handle(client net.Conn) {
	server, err := net.Dial("tcp", p.upstream)
	if err != nil {
		_ = client.Close()
		return
	}
	p.track(client, true)
	p.track(server, true)
	var once sync.Once
	closeBoth := func(cut bool) {
		once.Do(func() {
			if cut {
				p.cut.Add(1)
				p.disarm()
			}
			_ = client.Close()
			_ = server.Close()
			p.track(client, false)
			p.track(server, false)
		})
	}
	pipe := func(dst, src net.Conn, limitOf func(connPlan) int64) {
		var counted *connPlan // the plan passed is counted for
		var passed int64
		b := make([]byte, 32<<10)
		for {
			n, err := src.Read(b)
			p.mu.Lock()
			plan := p.armed
			p.mu.Unlock()
			if plan != counted {
				counted, passed = plan, 0
			}
			if plan != nil && limitOf(*plan) > 0 && passed+int64(n) >= limitOf(*plan) {
				_, _ = dst.Write(b[:limitOf(*plan)-passed])
				closeBoth(true)
				return
			}
			passed += int64(n)
			if _, werr := dst.Write(b[:n]); err != nil || werr != nil {
				closeBoth(false)
				return
			}
		}
	}
	go pipe(server, client, func(c connPlan) int64 { return c.upBytes })
	pipe(client, server, func(c connPlan) int64 { return c.downBytes })
}
