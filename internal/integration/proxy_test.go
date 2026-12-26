//go:build integration

package integration

import (
	"io"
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

// arm makes new connections break as plan says, until the first cut happens: the engine may
// open small connections (a SELECT, a lookup) before the one that carries the data.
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
		var plan connPlan
		if !down && p.armed != nil {
			plan = *p.armed
		}
		p.mu.Unlock()
		if down {
			p.cut.Add(1)
			_ = client.Close()
			continue
		}
		go p.handle(client, plan)
	}
}

func (p *faultProxy) handle(client net.Conn, plan connPlan) {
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
	pipe := func(dst, src net.Conn, limit int64) {
		if limit > 0 {
			if _, err := io.CopyN(dst, src, limit); err == nil {
				closeBoth(true)
				return
			}
			closeBoth(false)
			return
		}
		_, _ = io.Copy(dst, src)
		closeBoth(false)
	}
	go pipe(server, client, plan.upBytes)
	pipe(client, server, plan.downBytes)
}
