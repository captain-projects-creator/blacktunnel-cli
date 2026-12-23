package main

// Machine-readable mode (--json) for the desktop app and scripts.
//
// Every command prints exactly one JSON object on stdout, except `http`, which
// streams one JSON event per line (NDJSON) until it exits. Failures print
// {"error": "...", "code": "..."} and exit with status 1. Auth tokens are never
// printed: only the masked form ("bt_abcd…wxyz").
//
// `login --json` reads the token from stdin (one line) so it never appears in
// the process arguments, which other local users can see.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/blacktunnel/cli/internal/agent"
	"github.com/blacktunnel/cli/internal/auth"
	"github.com/blacktunnel/cli/internal/config"
	"github.com/blacktunnel/cli/internal/control"
	"github.com/blacktunnel/cli/internal/proxy"
)

func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--json" {
			return true
		}
	}
	return false
}

func withoutJSON(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a != "--json" {
			out = append(out, a)
		}
	}
	return out
}

var jsonMu sync.Mutex

func writeJSON(w io.Writer, v any) {
	jsonMu.Lock()
	defer jsonMu.Unlock()
	b, _ := json.Marshal(v)
	_, _ = w.Write(append(b, '\n'))
}

func errorJSON(err error) map[string]string {
	code := "error"
	var fe *agent.FatalError
	switch {
	case errors.As(err, &fe):
		code = fe.Code
	case errors.Is(err, auth.ErrUnauthorized):
		code = "unauthorized"
	case errors.Is(err, auth.ErrMalformed):
		code = "malformed_token"
	}
	return map[string]string{"error": err.Error(), "code": code}
}

type statusJSON struct {
	Version   string       `json:"version"`
	OS        string       `json:"os"`
	Gateway   string       `json:"gateway"`
	LoggedIn  bool         `json:"logged_in"`
	Token     string       `json:"token,omitempty"` // masked
	DeviceID  string       `json:"device_id,omitempty"`
	ConfigDir string       `json:"config_dir"`
	Tunnels   []tunnelJSON `json:"tunnels"`
}

type tunnelJSON struct {
	ID         string    `json:"id"`
	PID        int       `json:"pid"`
	LocalPort  int       `json:"local_port"`
	PublicURL  string    `json:"public_url,omitempty"`
	State      string    `json:"state"`
	StartedAt  time.Time `json:"started_at"`
	Reconnects int       `json:"reconnects"`
	LastError  string    `json:"last_error,omitempty"`
	Active     int64     `json:"active_connections"`
	Total      int64     `json:"total_connections"`
	Failed     int64     `json:"failed_local_dials"`
}

func listJSON() ([]tunnelJSON, error) {
	ts, views, err := discover()
	if err != nil {
		return nil, err
	}
	out := make([]tunnelJSON, 0, len(ts))
	for i, t := range ts {
		state := string(views[i].State)
		if t.Status == nil {
			state = "UNREACHABLE"
		}
		out = append(out, tunnelJSON{ID: t.Info.ID, PID: t.Info.PID, LocalPort: t.Info.LocalPort, PublicURL: views[i].PublicURL,
			State: state, StartedAt: t.Info.StartedAt, Reconnects: views[i].Reconnects, LastError: views[i].LastError,
			Active: views[i].Active, Total: views[i].Total, Failed: views[i].Failed})
	}
	return out, nil
}

func runJSON(cmd string, rest []string, out io.Writer) error {
	switch cmd {
	case "version":
		writeJSON(out, map[string]string{"version": Version, "os": runtime.GOOS + "/" + runtime.GOARCH})
		return nil
	case "status":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		dir, err := config.Dir()
		if err != nil {
			return err
		}
		ts, err := listJSON()
		if err != nil {
			return err
		}
		st := statusJSON{Version: Version, OS: runtime.GOOS + "/" + runtime.GOARCH, Gateway: cfg.Gateway(), LoggedIn: cfg.Token() != "",
			DeviceID: cfg.DeviceID, ConfigDir: dir, Tunnels: ts}
		if st.LoggedIn {
			st.Token = auth.Mask(cfg.Token())
		}
		writeJSON(out, st)
		return nil
	case "list", "ls":
		ts, err := listJSON()
		if err != nil {
			return err
		}
		writeJSON(out, map[string]any{"tunnels": ts})
		return nil
	case "stop":
		if len(rest) != 1 {
			return errors.New("usage: blacktunnel stop ID --json")
		}
		ts, _, err := discover()
		if err != nil {
			return err
		}
		for _, t := range ts {
			if t.Info.ID == rest[0] {
				if err := control.Stop(t); err != nil {
					return err
				}
				writeJSON(out, map[string]any{"stopped": t.Info.ID})
				return nil
			}
		}
		return fmt.Errorf("no running tunnel with id %q", rest[0])
	case "login":
		return loginJSON(rest, out)
	case "logout":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		cfg.AuthToken = ""
		if err := config.Save(cfg); err != nil {
			return err
		}
		writeJSON(out, map[string]bool{"logged_in": false})
		return nil
	case "config":
		if len(rest) == 2 && rest[0] == "set-gateway" {
			if err := config.ValidateGatewayURL(rest[1]); err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			cfg.GatewayURL = strings.TrimRight(rest[1], "/")
			if err := config.Save(cfg); err != nil {
				return err
			}
			writeJSON(out, map[string]string{"gateway": cfg.GatewayURL})
			return nil
		}
		return errors.New("only `config set-gateway URL` supports --json; use `login --json` to store a token")
	case "http":
		return httpJSON(rest, out)
	}
	return fmt.Errorf("command %q does not support --json", cmd)
}

// loginJSON reads one token line from stdin, verifies it with the gateway, and stores it.
func loginJSON(args []string, out io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if len(args) == 2 && args[0] == "--gateway" {
		if err := config.ValidateGatewayURL(args[1]); err != nil {
			return err
		}
		cfg.GatewayURL = args[1]
	} else if len(args) != 0 {
		return errors.New("usage: blacktunnel login --json [--gateway URL] < token")
	}
	tok, err := auth.Prompt(os.Stdin, io.Discard)
	if err != nil {
		return err
	}
	if !auth.WellFormed(tok) {
		return auth.ErrMalformed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	who, err := auth.Whoami(ctx, cfg.Gateway(), tok)
	if err != nil {
		return err
	}
	cfg.AuthToken = tok
	if _, err := config.EnsureDeviceID(&cfg); err != nil {
		return err
	}
	if err := config.Save(cfg); err != nil {
		return err
	}
	writeJSON(out, map[string]any{"logged_in": true, "user_id": who.UserID, "email": who.Email, "token": auth.Mask(tok), "gateway": cfg.Gateway(), "device_id": cfg.DeviceID})
	return nil
}

// httpJSON runs a tunnel and streams lifecycle events as NDJSON.
func httpJSON(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: blacktunnel http PORT --json")
	}
	port, err := proxy.ValidatePort(args[0])
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if changed, err := config.EnsureDeviceID(&cfg); err == nil && changed {
		_ = config.Save(cfg)
	}
	if err := config.ValidateGatewayURL(cfg.Gateway()); err != nil {
		return err
	}
	tok := cfg.Token()
	if tok == "" {
		return &agent.FatalError{Code: "not_logged_in", Msg: "not logged in"}
	}
	if !auth.WellFormed(tok) {
		return auth.ErrMalformed
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	emit := func(ev string, fields map[string]any) {
		m := map[string]any{"event": ev, "time": time.Now().UTC().Format(time.RFC3339Nano)}
		for k, v := range fields {
			m[k] = v
		}
		writeJSON(out, m)
	}
	a, err := agent.New(agent.Options{
		GatewayURL: cfg.Gateway(), Token: tok, LocalPort: port, HostHeader: fmt.Sprintf("localhost:%d", port),
		AgentVersion: Version, DeviceID: cfg.DeviceID, OS: runtime.GOOS + "/" + runtime.GOARCH,
		OnEvent: func(e agent.Event) {
			switch e.State {
			case agent.Online:
				emit("online", map[string]any{"public_url": e.PublicURL, "session_id": e.SessionID})
			case agent.Reconnecting:
				emit("reconnecting", map[string]any{"error": errString(e.Err), "attempt": e.Attempt, "delay_ms": e.Delay.Milliseconds()})
			case agent.Connecting:
				emit("connecting", map[string]any{"attempt": e.Attempt})
			case agent.Offline:
				emit("offline", map[string]any{"error": errString(e.Err)})
			}
		},
	})
	if err != nil {
		return err
	}
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	fields := map[string]any{"local_url": fmt.Sprintf("http://localhost:%d", port), "local_port": port, "pid": os.Getpid()}
	if ctl, err := control.Start(dir, port, statusProvider{a}); err == nil {
		defer ctl.Close()
		fields["id"] = ctl.Info.ID
		go func() {
			select {
			case <-ctl.StopRequested():
				stop()
			case <-ctx.Done():
			}
		}()
	}
	emit("started", fields)
	err = a.Run(ctx)
	if err != nil {
		e := errorJSON(err)
		emit("stopped", map[string]any{"error": e["error"], "code": e["code"]})
		return errSilent
	}
	emit("stopped", nil)
	return nil
}

// errSilent exits 1 without printing a second error object (the stream already reported it).
var errSilent = errors.New("")

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
