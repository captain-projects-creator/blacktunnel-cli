package proxy

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestValidatePort(t *testing.T) {
	for _, ok := range []string{"1", "80", "5173", "65535"} {
		if _, err := ValidatePort(ok); err != nil {
			t.Errorf("%s rejected", ok)
		}
	}
	for _, bad := range []string{"0", "65536", "-1", "abc", "", "80.5", "1e3"} {
		if _, err := ValidatePort(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTargetsAreLoopbackLiterals(t *testing.T) {
	f := &Forwarder{Port: 5173}
	got := f.Targets()
	if len(got) != 2 || got[0] != "127.0.0.1:5173" || got[1] != "[::1]:5173" {
		t.Fatal(got)
	}
}

func TestForwardEchoWithHalfClose(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		b, _ := io.ReadAll(c) // reads until the agent half-closes
		c.Write([]byte("got:" + string(b)))
		c.Close()
	}()
	f := &Forwarder{Port: ln.Addr().(*net.TCPAddr).Port}
	agentSide, gwSide := tcpPair(t)
	go f.Handle(agentSide)
	gwSide.Write([]byte("hello"))
	gwSide.(*net.TCPConn).CloseWrite()
	b, _ := io.ReadAll(gwSide)
	if string(b) != "got:hello" {
		t.Fatalf("%q", b)
	}
	if !f.Wait(2 * time.Second) {
		t.Fatal("stream not finished")
	}
	if _, total, failed := f.Stats(); total != 1 || failed != 0 {
		t.Fatal(total, failed)
	}
}

func TestUnreachableLocalAppReturns502(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	f := &Forwarder{Port: port, DialTimeout: time.Second}
	agentSide, gwSide := tcpPair(t)
	go f.Handle(agentSide)
	resp, err := http.ReadResponse(bufio.NewReader(gwSide), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 502 || resp.Header.Get("X-BlackTunnel-Error") != "local_unreachable" || !strings.Contains(string(b), "localhost:") {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	if _, _, failed := f.Stats(); failed != 1 {
		t.Fatal("failure not counted")
	}
}

func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ch := make(chan net.Conn)
	go func() { c, _ := ln.Accept(); ch <- c }()
	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c2 := <-ch
	t.Cleanup(func() { c1.Close(); c2.Close() })
	return c2, c1
}
