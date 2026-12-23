// Package wsmux runs a yamux session over a WebSocket connection.
// It is shared by the Gateway (server side) and the CLI Agent (client side).
package wsmux

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/blacktunnel/gateway/pkg/protocol"
	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// Config tunes the multiplexer.
type Config struct {
	KeepAliveInterval time.Duration // yamux ping interval; a missed ping closes the session
	WriteTimeout      time.Duration // per-frame write timeout
	StreamWindow      uint32        // per-stream flow-control window (backpressure)
	AcceptBacklog     int
}

// DefaultConfig returns conservative defaults.
func DefaultConfig() Config {
	return Config{
		KeepAliveInterval: 15 * time.Second,
		WriteTimeout:      10 * time.Second,
		StreamWindow:      256 * 1024,
		AcceptBacklog:     256,
	}
}

func (c Config) yamux() *yamux.Config {
	y := yamux.DefaultConfig()
	y.EnableKeepAlive = true
	if c.KeepAliveInterval > 0 {
		y.KeepAliveInterval = c.KeepAliveInterval
	}
	if c.WriteTimeout > 0 {
		y.ConnectionWriteTimeout = c.WriteTimeout
	}
	if c.StreamWindow >= 256*1024 {
		y.MaxStreamWindowSize = c.StreamWindow
	}
	if c.AcceptBacklog > 0 {
		y.AcceptBacklog = c.AcceptBacklog
	}
	y.LogOutput = io.Discard
	return y
}

// Accept upgrades an HTTP request to a WebSocket and starts the gateway side
// (yamux client: the gateway opens data streams). The returned session lives
// until it is closed or the connection fails; ctx is not retained.
func Accept(w http.ResponseWriter, r *http.Request, cfg Config) (*yamux.Session, error) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, err
	}
	return wrap(c, cfg, false)
}

// Dial connects to a gateway agent endpoint and starts the agent side
// (yamux server: the agent accepts data streams).
func Dial(ctx context.Context, url string, header http.Header, client *http.Client, cfg Config) (*yamux.Session, *http.Response, error) {
	c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader:      header,
		HTTPClient:      client,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, resp, err
	}
	s, err := wrap(c, cfg, true)
	return s, resp, err
}

func wrap(c *websocket.Conn, cfg Config, agentSide bool) (*yamux.Session, error) {
	c.SetReadLimit(protocol.MaxWebSocketMessage)
	// The NetConn context must outlive the request; the yamux session owns closing it.
	conn := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	var (
		s   *yamux.Session
		err error
	)
	if agentSide {
		s, err = yamux.Server(conn, cfg.yamux())
	} else {
		s, err = yamux.Client(conn, cfg.yamux())
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

// Ensure net.Conn is what yamux streams provide.
var _ net.Conn = (*yamux.Stream)(nil)
