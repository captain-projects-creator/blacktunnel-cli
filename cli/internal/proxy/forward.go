// Package proxy forwards gateway streams to the local application.
//
// Destinations are fixed to loopback literals (127.0.0.1, then ::1) and a
// validated port. Hostnames are never resolved, so neither DNS rebinding nor a
// tampered hosts file can redirect traffic to another machine, and the agent
// cannot be used to reach private-network services (SSRF). The agent does not
// interpret HTTP, so it never follows redirects.
package proxy

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// ValidatePort parses a TCP port number 1..65535.
func ValidatePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid port %q: must be a number between 1 and 65535", s)
	}
	return n, nil
}

// Forwarder pipes streams to a loopback port.
type Forwarder struct {
	Port        int
	DialTimeout time.Duration

	active atomic.Int64
	total  atomic.Int64
	failed atomic.Int64
	wg     sync.WaitGroup
}

// Targets returns the loopback addresses tried, in order.
func (f *Forwarder) Targets() []string {
	p := strconv.Itoa(f.Port)
	return []string{net.JoinHostPort("127.0.0.1", p), net.JoinHostPort("::1", p)}
}

// Handle serves one stream; it returns when both directions are done.
func (f *Forwarder) Handle(stream net.Conn) {
	f.wg.Add(1)
	defer f.wg.Done()
	f.active.Add(1)
	defer f.active.Add(-1)
	f.total.Add(1)
	defer stream.Close()

	local, err := f.dial()
	if err != nil {
		f.failed.Add(1)
		writeUnavailable(stream, f.Port)
		return
	}
	defer local.Close()
	pipe(stream, local)
}

func (f *Forwarder) dial() (net.Conn, error) {
	to := f.DialTimeout
	if to == 0 {
		to = 5 * time.Second
	}
	var errs []error
	for _, addr := range f.Targets() {
		c, err := net.DialTimeout("tcp", addr, to)
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

// Wait blocks until all in-flight streams finish or timeout elapses.
func (f *Forwarder) Wait(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() { f.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// Stats returns active, total and failed stream counts.
func (f *Forwarder) Stats() (active, total, failed int64) {
	return f.active.Load(), f.total.Load(), f.failed.Load()
}

type closeWriter interface{ CloseWrite() error }

// pipe copies both ways, propagating half-close so request/response framing
// and WebSocket closes behave like a direct connection.
func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(closeWriter); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	wg.Add(2)
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

func writeUnavailable(w net.Conn, port int) {
	body := fmt.Sprintf(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Local app unreachable · BLACKTUNNEL</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#000;color:#fff;font:16px/1.5 system-ui,sans-serif}
main{max-width:34rem;padding:2rem;border:1px solid #292929;background:#111;border-radius:12px}.b{letter-spacing:.3em;font-size:.75rem;color:#999}
h1{font-weight:500;margin:.5rem 0}p{color:#999;margin:0}</style></head><body><main><div class="b">BLACKTUNNEL</div>
<h1>502 — Local app unreachable</h1><p>The tunnel is online, but nothing is listening on localhost:%d on the developer's machine.</p></main></body></html>`, port)
	_ = w.SetWriteDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(w, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nCache-Control: no-store\r\nX-BlackTunnel-Error: local_unreachable\r\nConnection: close\r\n\r\n%s", len(body), body)
}
