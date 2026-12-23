// Package control lets `list`, `stop` and `status` (and later the desktop app)
// talk to running tunnels.
//
// Each running `blacktunnel http` process serves a tiny HTTP API on a random
// 127.0.0.1 port and writes <config dir>/run/<id>.json with that address and
// a random 256-bit secret. Requests must present the secret (constant-time
// compare); the state file is owner-only, so only the same OS user can control
// a tunnel. The auth token is never part of the state file or the API.
package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SecretHeader carries the per-tunnel control secret.
const SecretHeader = "X-BlackTunnel-Control"

// Info is the content of a state file.
type Info struct {
	ID        string    `json:"id"`
	PID       int       `json:"pid"`
	Addr      string    `json:"addr"`
	Secret    string    `json:"secret"`
	LocalPort int       `json:"local_port"`
	StartedAt time.Time `json:"started_at"`
}

// Provider supplies live status for the control API.
type Provider interface {
	StatusJSON() any
}

// Server is a running control endpoint.
type Server struct {
	Info Info
	path string
	srv  *http.Server
	ln   net.Listener
	stop chan struct{}
}

// RunDir returns the directory holding state files.
func RunDir(configDir string) string { return filepath.Join(configDir, "run") }

// Start begins serving and writes the state file. stopFn runs on a stop request.
func Start(configDir string, localPort int, p Provider) (*Server, error) {
	dir := RunDir(configDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	secret := make([]byte, 32)
	id := make([]byte, 4)
	if _, err := rand.Read(secret); err != nil {
		ln.Close()
		return nil, err
	}
	_, _ = rand.Read(id)
	s := &Server{
		Info: Info{ID: hex.EncodeToString(id), PID: os.Getpid(), Addr: ln.Addr().String(),
			Secret: hex.EncodeToString(secret), LocalPort: localPort, StartedAt: time.Now().UTC()},
		ln: ln, stop: make(chan struct{}),
	}
	s.path = filepath.Join(dir, s.Info.ID+".json")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.auth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": s.Info.ID, "pid": s.Info.PID, "started_at": s.Info.StartedAt, "tunnel": p.StatusJSON()})
	}))
	mux.HandleFunc("POST /v1/stop", s.auth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		select {
		case <-s.stop:
		default:
			close(s.stop)
		}
	}))
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := writeJSON(s.path, s.Info); err != nil {
		ln.Close()
		return nil, err
	}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// StopRequested is closed when a client asks this tunnel to stop.
func (s *Server) StopRequested() <-chan struct{} { return s.stop }

// Close stops serving and removes the state file.
func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
	_ = os.Remove(s.path)
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Reject browser-originated requests (DNS rebinding / CSRF against loopback).
		if r.Header.Get("Origin") != "" || !strings.HasPrefix(r.Host, "127.0.0.1:") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		got := r.Header.Get(SecretHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.Info.Secret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// Tunnel is a discovered running tunnel.
type Tunnel struct {
	Info   Info
	Status json.RawMessage // nil when unreachable
}

// Discover lists running tunnels and removes state files of dead ones.
func Discover(configDir string) ([]Tunnel, error) {
	entries, err := os.ReadDir(RunDir(configDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Tunnel
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(RunDir(configDir), e.Name())
		var info Info
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, &info) != nil || info.Addr == "" {
			_ = os.Remove(p)
			continue
		}
		st, err := call(info, http.MethodGet, "/v1/status")
		if err != nil {
			_ = os.Remove(p) // process is gone
			continue
		}
		out = append(out, Tunnel{Info: info, Status: st})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Info.StartedAt.Before(out[j].Info.StartedAt) })
	return out, nil
}

// Stop asks a tunnel to stop.
func Stop(t Tunnel) error {
	_, err := call(t.Info, http.MethodPost, "/v1/stop")
	return err
}

func call(info Info, method, path string) (json.RawMessage, error) {
	if !strings.HasPrefix(info.Addr, "127.0.0.1:") {
		return nil, errors.New("refusing non-loopback control address")
	}
	req, err := http.NewRequest(method, "http://"+info.Addr+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(SecretHeader, info.Secret)
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("control %s: %s", path, resp.Status)
	}
	return b, nil
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
