// Package protocol defines the Gateway <-> Agent wire protocol.
//
// Transport: the agent opens a WebSocket to AgentPath, authenticating with
// "Authorization: Bearer <token>". The WebSocket carries a yamux session.
// The agent opens the first stream (the control stream) and sends a Hello;
// the gateway answers Welcome or Error. Afterwards the gateway opens one yamux
// stream per proxied TCP connection (HTTP/1.1, including WebSocket upgrades);
// the agent pipes each stream to its local loopback port.
//
// Control messages are newline-delimited JSON, each at most MaxMessageBytes.
package protocol

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// Version is the protocol version spoken by this build.
	Version = 1
	// AgentPath is the WebSocket endpoint agents connect to.
	AgentPath = "/v1/agent"
	// WhoamiPath validates a token without opening a tunnel (same auth and rate limit).
	WhoamiPath = "/v1/agent/whoami"
	// MaxMessageBytes bounds one control message.
	MaxMessageBytes = 64 << 10
	// MaxWebSocketMessage bounds one WebSocket message carrying yamux frames.
	MaxWebSocketMessage = 4 << 20
)

// Message types.
const (
	TypeHello   = "hello"
	TypeWelcome = "welcome"
	TypeError   = "error"
	TypeClose   = "close"
)

// Error codes returned in Message.Code.
const (
	CodeUnsupportedVersion = "unsupported_version"
	CodeBadRequest         = "bad_request"
	CodeTunnelLimit        = "tunnel_limit"
	CodeHostnameUnavail    = "hostname_unavailable"
	CodeCapacity           = "capacity"
	CodeRevoked            = "revoked"
	CodeShutdown           = "shutdown"
	CodeStopped            = "stopped" // tunnel stopped from the dashboard or by an admin
)

// Agent identification headers sent on the WebSocket upgrade (and whoami),
// so the token verifier can register the device during authentication.
const (
	HeaderDeviceID     = "X-BlackTunnel-Device"
	HeaderOS           = "X-BlackTunnel-OS"
	HeaderAgentVersion = "X-BlackTunnel-Agent-Version"
)

// Hello is sent by the agent on the control stream.
type Hello struct {
	ProtocolVersion int    `json:"protocol_version"`
	AgentVersion    string `json:"agent_version"`
	Proto           string `json:"proto"`                 // "http"
	LocalPort       int    `json:"local_port"`            // informational
	Subdomain       string `json:"subdomain,omitempty"`   // request a previously held label (reconnect)
	HostHeader      string `json:"host_header,omitempty"` // rewrite Host sent upstream, e.g. "localhost:5173"
	DeviceID        string `json:"device_id,omitempty"`
	OS              string `json:"os,omitempty"`
}

// Welcome is the gateway's successful reply.
type Welcome struct {
	SessionID           string `json:"session_id"`
	Subdomain           string `json:"subdomain"`
	Hostname            string `json:"hostname"`
	PublicURL           string `json:"public_url"`
	HeartbeatIntervalMS int64  `json:"heartbeat_interval_ms"`
}

// Whoami is the response of WhoamiPath.
type Whoami struct {
	UserID          string `json:"user_id"`
	TokenID         string `json:"token_id"`
	Email           string `json:"email,omitempty"`
	ProtocolVersion int    `json:"protocol_version"`
	GatewayVersion  string `json:"gateway_version"`
}

// Message is the envelope for every control message.
type Message struct {
	Type    string   `json:"type"`
	Hello   *Hello   `json:"hello,omitempty"`
	Welcome *Welcome `json:"welcome,omitempty"`
	Code    string   `json:"code,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// ErrMessageTooLarge is returned when a control message exceeds MaxMessageBytes.
var ErrMessageTooLarge = errors.New("protocol: control message too large")

// Write encodes m as one JSON line.
func Write(w io.Writer, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b)+1 > MaxMessageBytes {
		return ErrMessageTooLarge
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// Reader reads control messages from a stream.
type Reader struct{ br *bufio.Reader }

// NewReader wraps r.
func NewReader(r io.Reader) *Reader {
	return &Reader{br: bufio.NewReaderSize(r, MaxMessageBytes)}
}

// Read returns the next message.
func (r *Reader) Read() (Message, error) {
	var m Message
	line, err := r.br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return m, ErrMessageTooLarge
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return m, fmt.Errorf("protocol: decode: %w", err)
	}
	if m.Type == "" {
		return m, errors.New("protocol: missing message type")
	}
	return m, nil
}
