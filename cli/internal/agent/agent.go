// Package agent runs one tunnel: it connects to the gateway, keeps the session
// alive, forwards streams to the local port and reconnects with exponential
// backoff and full jitter.
package agent

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/blacktunnel/cli/internal/proxy"
	"github.com/blacktunnel/gateway/pkg/protocol"
	"github.com/blacktunnel/gateway/pkg/wsmux"
	"github.com/hashicorp/yamux"
)

// State of the tunnel.
type State string

// States.
const (
	Connecting   State = "CONNECTING"
	Online       State = "ONLINE"
	Reconnecting State = "RECONNECTING"
	Offline      State = "OFFLINE"
)

// Event reports a state change.
type Event struct {
	State     State
	PublicURL string
	SessionID string
	Err       error
	Attempt   int
	Delay     time.Duration
}

// Options configure a tunnel.
type Options struct {
	GatewayURL   string // ws:// or wss:// base
	Token        string
	LocalPort    int
	HostHeader   string // "" = preserve the public Host
	AgentVersion string
	DeviceID     string
	OS           string
	MinBackoff   time.Duration
	MaxBackoff   time.Duration
	DrainTimeout time.Duration
	OnEvent      func(Event)
}

// FatalError stops reconnection (bad token, revoked, unsupported, limits).
type FatalError struct {
	Code string
	Msg  string
}

func (e *FatalError) Error() string { return e.Msg }

// ErrUnauthorized is returned when the gateway rejects the token.
var ErrUnauthorized = &FatalError{Code: "unauthorized", Msg: "the gateway rejected the auth token (invalid, revoked or expired); run `blacktunnel login`"}

// Agent is a running tunnel.
type Agent struct {
	o   Options
	fwd *proxy.Forwarder

	mu        sync.RWMutex
	state     State
	publicURL string
	sessionID string
	subdomain string
	lastErr   error
	connected time.Time
	reconnect int
}

// New validates options and creates an agent.
func New(o Options) (*Agent, error) {
	if o.LocalPort < 1 || o.LocalPort > 65535 {
		return nil, errors.New("local port out of range")
	}
	if o.Token == "" {
		return nil, errors.New("no auth token configured; run `blacktunnel login`")
	}
	if o.MinBackoff == 0 {
		o.MinBackoff = 500 * time.Millisecond
	}
	if o.MaxBackoff == 0 {
		o.MaxBackoff = 30 * time.Second
	}
	if o.DrainTimeout == 0 {
		o.DrainTimeout = 5 * time.Second
	}
	return &Agent{o: o, fwd: &proxy.Forwarder{Port: o.LocalPort}, state: Connecting}, nil
}

// Status is a snapshot for status/list commands.
type Status struct {
	State      State     `json:"state"`
	PublicURL  string    `json:"public_url"`
	SessionID  string    `json:"session_id"`
	LocalPort  int       `json:"local_port"`
	Connected  time.Time `json:"connected_at"`
	Reconnects int       `json:"reconnects"`
	LastError  string    `json:"last_error,omitempty"`
	Active     int64     `json:"active_streams"`
	Total      int64     `json:"total_streams"`
	Failed     int64     `json:"failed_local_dials"`
}

// Status returns the current status.
func (a *Agent) Status() Status {
	a.mu.RLock()
	defer a.mu.RUnlock()
	act, tot, fail := a.fwd.Stats()
	s := Status{State: a.state, PublicURL: a.publicURL, SessionID: a.sessionID, LocalPort: a.o.LocalPort,
		Connected: a.connected, Reconnects: a.reconnect, Active: act, Total: tot, Failed: fail}
	if a.lastErr != nil {
		s.LastError = a.lastErr.Error()
	}
	return s
}

func (a *Agent) emit(e Event) {
	a.mu.Lock()
	a.state = e.State
	if e.PublicURL != "" {
		a.publicURL = e.PublicURL
	}
	if e.SessionID != "" {
		a.sessionID = e.SessionID
	}
	if e.Err != nil {
		a.lastErr = e.Err
	}
	if e.State == Online {
		a.connected = time.Now()
	}
	if e.State == Reconnecting {
		a.reconnect++
	}
	a.mu.Unlock()
	if a.o.OnEvent != nil {
		a.o.OnEvent(e)
	}
}

// Run keeps the tunnel up until ctx is cancelled or a fatal error occurs.
func (a *Agent) Run(ctx context.Context) error {
	attempt := 0
	for {
		a.emit(Event{State: Connecting, Attempt: attempt})
		online, err := a.runOnce(ctx)
		if ctx.Err() != nil {
			a.emit(Event{State: Offline})
			return nil
		}
		var fe *FatalError
		if errors.As(err, &fe) {
			a.emit(Event{State: Offline, Err: err})
			return err
		}
		if online {
			attempt = 0 // a session was established: restart backoff
		}
		delay := Backoff(attempt, a.o.MinBackoff, a.o.MaxBackoff)
		attempt++
		a.emit(Event{State: Reconnecting, Err: err, Attempt: attempt, Delay: delay})
		select {
		case <-ctx.Done():
			a.emit(Event{State: Offline})
			return nil
		case <-time.After(delay):
		}
	}
}

// Backoff returns a full-jitter exponential delay: uniform in [0, min(max, base*2^attempt)],
// never below base/2 so retries are not hot-looped.
func Backoff(attempt int, base, max time.Duration) time.Duration {
	ceil := max
	if attempt < 30 {
		if c := base << attempt; c > 0 && c < max {
			ceil = c
		}
	}
	d := time.Duration(rand.Int64N(int64(ceil) + 1))
	if d < base/2 {
		d = base / 2
	}
	return d
}

// runOnce performs one connection lifecycle. online reports whether a Welcome was received.
func (a *Agent) runOnce(ctx context.Context) (online bool, err error) {
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+a.o.Token)
	h.Set("User-Agent", "blacktunnel-cli/"+a.o.AgentVersion)
	if a.o.DeviceID != "" {
		h.Set(protocol.HeaderDeviceID, a.o.DeviceID)
	}
	h.Set(protocol.HeaderOS, a.o.OS)
	h.Set(protocol.HeaderAgentVersion, a.o.AgentVersion)
	cfg := wsmux.DefaultConfig()
	mux, resp, err := wsmux.Dial(dctx, strings.TrimRight(a.o.GatewayURL, "/")+protocol.AgentPath, h, nil, cfg)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return false, ErrUnauthorized
		}
		if resp != nil {
			return false, fmt.Errorf("gateway refused connection: %s", resp.Status)
		}
		return false, fmt.Errorf("cannot reach gateway: %w", err)
	}
	defer mux.Close()

	ctrl, err := mux.OpenStream()
	if err != nil {
		return false, err
	}
	a.mu.RLock()
	sub := a.subdomain
	a.mu.RUnlock()
	hello := protocol.Hello{
		ProtocolVersion: protocol.Version, AgentVersion: a.o.AgentVersion, Proto: "http",
		LocalPort: a.o.LocalPort, Subdomain: sub, HostHeader: a.o.HostHeader, DeviceID: a.o.DeviceID, OS: a.o.OS,
	}
	if err := protocol.Write(ctrl, protocol.Message{Type: protocol.TypeHello, Hello: &hello}); err != nil {
		return false, err
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(15 * time.Second))
	rd := protocol.NewReader(ctrl)
	m, err := rd.Read()
	_ = ctrl.SetReadDeadline(time.Time{})
	if err != nil {
		return false, fmt.Errorf("handshake: %w", err)
	}
	if m.Type == protocol.TypeError {
		switch m.Code {
		case protocol.CodeHostnameUnavail:
			// Our previous subdomain expired or was taken: get a new one next time.
			a.mu.Lock()
			a.subdomain = ""
			a.mu.Unlock()
			return false, errors.New("previous public URL is no longer available; requesting a new one")
		case protocol.CodeCapacity, protocol.CodeShutdown:
			return false, errors.New("gateway busy: " + m.Reason)
		default:
			return false, &FatalError{Code: m.Code, Msg: "gateway refused tunnel: " + m.Reason}
		}
	}
	if m.Type != protocol.TypeWelcome || m.Welcome == nil {
		return false, errors.New("handshake: unexpected message " + m.Type)
	}
	w := m.Welcome
	a.mu.Lock()
	a.subdomain = w.Subdomain
	a.mu.Unlock()
	a.emit(Event{State: Online, PublicURL: w.PublicURL, SessionID: w.SessionID})

	closeMsg := make(chan protocol.Message, 1)
	go func() {
		for {
			m, err := rd.Read()
			if err != nil {
				return
			}
			if m.Type == protocol.TypeClose {
				closeMsg <- m
				return
			}
		}
	}()
	go a.acceptLoop(mux)

	select {
	case <-ctx.Done():
		_ = ctrl.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = protocol.Write(ctrl, protocol.Message{Type: protocol.TypeClose, Reason: "agent stopping"})
		a.fwd.Wait(a.o.DrainTimeout)
		return true, nil
	case m := <-closeMsg:
		<-mux.CloseChan()
		if fe := closeFatal(m); fe != nil {
			return true, fe
		}
		return true, fmt.Errorf("gateway closed the tunnel: %s", firstNonEmpty(m.Reason, m.Code))
	case <-mux.CloseChan():
		// A close message may race with connection teardown.
		select {
		case m := <-closeMsg:
			if fe := closeFatal(m); fe != nil {
				return true, fe
			}
		case <-time.After(50 * time.Millisecond):
		}
		return true, errors.New("connection to gateway lost")
	}
}

func (a *Agent) acceptLoop(mux *yamux.Session) {
	for {
		st, err := mux.AcceptStream()
		if err != nil {
			return
		}
		go a.fwd.Handle(st)
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return "unknown reason"
}

var _ net.Conn = (*yamux.Stream)(nil)

// closeFatal maps gateway close codes that must not trigger a reconnect.
func closeFatal(m protocol.Message) *FatalError {
	switch m.Code {
	case protocol.CodeRevoked:
		return &FatalError{Code: m.Code, Msg: "the gateway closed the tunnel: " + firstNonEmpty(m.Reason, "auth token revoked or expired")}
	case protocol.CodeStopped:
		return &FatalError{Code: m.Code, Msg: "the tunnel was stopped from the BLACKTUNNEL dashboard"}
	}
	return nil
}
