// Command blacktunnel is the BLACKTUNNEL CLI agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/blacktunnel/cli/internal/agent"
	"github.com/blacktunnel/cli/internal/auth"
	"github.com/blacktunnel/cli/internal/config"
	"github.com/blacktunnel/cli/internal/control"
	"github.com/blacktunnel/cli/internal/proxy"
	"github.com/blacktunnel/gateway/pkg/protocol"
)

// Version is set with -ldflags "-X main.Version=..."
var Version = "0.1.0-dev"

const usage = `BLACKTUNNEL — CONNECT LOCAL. GO GLOBAL.

Usage:
  blacktunnel login [--gateway URL]          save an auth token (hidden input, verified with the gateway)
  blacktunnel logout                         remove the saved auth token
  blacktunnel config add-authtoken TOKEN     save a token without prompting (scripts/CI)
  blacktunnel config set-gateway URL         set the gateway (ws://127.0.0.1:8001 locally, wss:// otherwise)
  blacktunnel config show                    show configuration (token masked)
  blacktunnel http PORT [--host-header MODE] expose http://localhost:PORT
        MODE: rewrite (default, Host becomes localhost:PORT), preserve, or an explicit host[:port]
  blacktunnel list                           list running tunnels on this machine
  blacktunnel stop [ID | --all]              stop a running tunnel
  blacktunnel status                         show login and tunnel status
  blacktunnel version                        print version
  blacktunnel help                           show this help

Add --json to version, status, list, stop, login (token on stdin), logout,
config set-gateway or http for machine-readable output (used by the desktop app).
`

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if err != nil {
		if wantsJSON(os.Args[1:]) {
			if err != errSilent {
				writeJSON(os.Stdout, errorJSON(err))
			}
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
}

func run(args []string, out, errOut io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	jsonMode := wantsJSON(args)
	args = withoutJSON(args)
	if len(args) == 0 {
		return errors.New("missing command")
	}
	cmd, rest := args[0], args[1:]
	if jsonMode {
		return runJSON(cmd, rest, out)
	}
	switch cmd {
	case "login":
		return cmdLogin(rest, out)
	case "logout":
		return cmdLogout(out)
	case "config":
		return cmdConfig(rest, out)
	case "http":
		return cmdHTTP(rest, out, errOut)
	case "list", "ls":
		return cmdList(out)
	case "stop":
		return cmdStop(rest, out)
	case "status":
		return cmdStatus(out)
	case "version", "--version", "-v":
		fmt.Fprintf(out, "blacktunnel %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "help", "--help", "-h":
		fmt.Fprint(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q (see `blacktunnel help`)", cmd)
}

func cmdLogin(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	gw := fs.String("gateway", "", "gateway URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *gw != "" {
		if err := config.ValidateGatewayURL(*gw); err != nil {
			return err
		}
		cfg.GatewayURL = *gw
	}
	tok, err := auth.Prompt(os.Stdin, out)
	if err != nil {
		return err
	}
	if !auth.WellFormed(tok) {
		return auth.ErrMalformed
	}
	who, err := auth.Whoami(context.Background(), cfg.Gateway(), tok)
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
	fmt.Fprintf(out, "Logged in as %s (token %s). Gateway: %s\n", accountName(who), auth.Mask(tok), cfg.Gateway())
	return nil
}

func cmdLogout(out io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.AuthToken == "" {
		fmt.Fprintln(out, "Not logged in.")
		return nil
	}
	cfg.AuthToken = ""
	if err := config.Save(cfg); err != nil {
		return err
	}
	fmt.Fprintln(out, "Logged out. The token was removed from this machine (revoke it in the dashboard to disable it everywhere).")
	return nil
}

func cmdConfig(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: blacktunnel config add-authtoken TOKEN | set-gateway URL | show")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	switch args[0] {
	case "add-authtoken":
		if len(args) != 2 {
			return errors.New("usage: blacktunnel config add-authtoken TOKEN")
		}
		if !auth.WellFormed(args[1]) {
			return auth.ErrMalformed
		}
		cfg.AuthToken = args[1]
		if _, err := config.EnsureDeviceID(&cfg); err != nil {
			return err
		}
		if err := config.Save(cfg); err != nil {
			return err
		}
		p, _ := config.Path()
		fmt.Fprintf(out, "Auth token %s saved to %s\n", auth.Mask(args[1]), p)
		return nil
	case "set-gateway":
		if len(args) != 2 {
			return errors.New("usage: blacktunnel config set-gateway URL")
		}
		if err := config.ValidateGatewayURL(args[1]); err != nil {
			return err
		}
		cfg.GatewayURL = strings.TrimRight(args[1], "/")
		if err := config.Save(cfg); err != nil {
			return err
		}
		fmt.Fprintln(out, "Gateway set to", cfg.GatewayURL)
		return nil
	case "show":
		p, _ := config.Path()
		fmt.Fprintf(out, "Config:  %s\nGateway: %s\nToken:   %s\nDevice:  %s\n", p, cfg.Gateway(), auth.Mask(cfg.Token()), cfg.DeviceID)
		return nil
	}
	return fmt.Errorf("unknown config command %q", args[0])
}

// splitFlags separates flags from positional args so flags may follow the port.
func splitFlags(args []string) (flags, pos []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return
}

func cmdHTTP(args []string, out, errOut io.Writer) error {
	fl, pos := splitFlags(args)
	fs := flag.NewFlagSet("http", flag.ContinueOnError)
	hostMode := fs.String("host-header", "rewrite", "rewrite | preserve | host[:port]")
	gw := fs.String("gateway", "", "gateway URL override")
	if err := fs.Parse(fl); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: blacktunnel http PORT")
	}
	port, err := proxy.ValidatePort(pos[0])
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
	gateway := cfg.Gateway()
	if *gw != "" {
		gateway = *gw
	}
	if err := config.ValidateGatewayURL(gateway); err != nil {
		return err
	}
	tok := cfg.Token()
	if tok == "" {
		return errors.New("not logged in: run `blacktunnel login` or `blacktunnel config add-authtoken TOKEN`")
	}
	if !auth.WellFormed(tok) {
		return auth.ErrMalformed
	}
	hostHeader := ""
	switch *hostMode {
	case "rewrite":
		hostHeader = fmt.Sprintf("localhost:%d", port)
	case "preserve":
	default:
		hostHeader = *hostMode
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ui := &console{out: out, local: fmt.Sprintf("http://localhost:%d", port)}
	a, err := agent.New(agent.Options{
		GatewayURL: gateway, Token: tok, LocalPort: port, HostHeader: hostHeader,
		AgentVersion: Version, DeviceID: cfg.DeviceID, OS: runtime.GOOS + "/" + runtime.GOARCH,
		OnEvent: ui.event,
	})
	if err != nil {
		return err
	}
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	ctl, err := control.Start(dir, port, statusProvider{a})
	if err != nil {
		fmt.Fprintln(errOut, "warning: local control endpoint unavailable (list/stop won't see this tunnel):", err)
	} else {
		defer ctl.Close()
		go func() {
			select {
			case <-ctl.StopRequested():
				stop()
			case <-ctx.Done():
			}
		}()
	}
	fmt.Fprint(out, "BLACKTUNNEL\n\nStarting tunnel...\n")
	err = a.Run(ctx)
	fmt.Fprintln(out, "\nTunnel stopped.")
	return err
}

type statusProvider struct{ a *agent.Agent }

func (s statusProvider) StatusJSON() any { return s.a.Status() }

type console struct {
	out    io.Writer
	local  string
	online bool
}

func (c *console) event(e agent.Event) {
	switch e.State {
	case agent.Online:
		if !c.online {
			fmt.Fprintf(c.out, "\nLocal:\n%s\n\nPublic:\n%s\n\nStatus:\nONLINE\n\nPress CTRL+C to stop.\n", c.local, e.PublicURL)
		} else {
			fmt.Fprintf(c.out, "[%s] ONLINE again: %s\n", time.Now().Format("15:04:05"), e.PublicURL)
		}
		c.online = true
	case agent.Reconnecting:
		fmt.Fprintf(c.out, "[%s] %v — reconnecting in %s\n", time.Now().Format("15:04:05"), e.Err, e.Delay.Round(100*time.Millisecond))
	case agent.Offline:
		if e.Err != nil {
			fmt.Fprintf(c.out, "[%s] OFFLINE: %v\n", time.Now().Format("15:04:05"), e.Err)
		}
	}
}

type tunnelView struct {
	agent.Status
}

func discover() ([]control.Tunnel, []tunnelView, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, nil, err
	}
	ts, err := control.Discover(dir)
	if err != nil {
		return nil, nil, err
	}
	views := make([]tunnelView, len(ts))
	for i, t := range ts {
		var env struct {
			Tunnel agent.Status `json:"tunnel"`
		}
		_ = json.Unmarshal(t.Status, &env)
		views[i] = tunnelView{env.Tunnel}
	}
	return ts, views, nil
}

func cmdList(out io.Writer) error {
	ts, views, err := discover()
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		fmt.Fprintln(out, "No tunnels running.")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tPID\tLOCAL\tPUBLIC\tSTATUS\tSTARTED")
	for i, t := range ts {
		fmt.Fprintf(tw, "%s\t%d\thttp://localhost:%d\t%s\t%s\t%s\n", t.Info.ID, t.Info.PID, t.Info.LocalPort,
			views[i].PublicURL, views[i].State, t.Info.StartedAt.Local().Format("15:04:05"))
	}
	return tw.Flush()
}

func cmdStop(args []string, out io.Writer) error {
	ts, _, err := discover()
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		fmt.Fprintln(out, "No tunnels running.")
		return nil
	}
	var targets []control.Tunnel
	switch {
	case len(args) == 1 && args[0] == "--all":
		targets = ts
	case len(args) == 1:
		for _, t := range ts {
			if t.Info.ID == args[0] {
				targets = append(targets, t)
			}
		}
		if len(targets) == 0 {
			return fmt.Errorf("no running tunnel with id %q (see `blacktunnel list`)", args[0])
		}
	case len(args) == 0 && len(ts) == 1:
		targets = ts
	default:
		return errors.New("several tunnels are running: use `blacktunnel stop ID` or `blacktunnel stop --all`")
	}
	for _, t := range targets {
		if err := control.Stop(t); err != nil {
			return fmt.Errorf("stop %s: %w", t.Info.ID, err)
		}
		fmt.Fprintf(out, "Stopping %s (localhost:%d)\n", t.Info.ID, t.Info.LocalPort)
	}
	return nil
}

func cmdStatus(out io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	login := "not logged in"
	if cfg.Token() != "" {
		login = "token " + auth.Mask(cfg.Token())
	}
	fmt.Fprintf(out, "BLACKTUNNEL %s\nGateway: %s\nAuth:    %s\n\n", Version, cfg.Gateway(), login)
	return cmdList(out)
}

// accountName is what login shows: the account email, or the user ID for gateways
// that do not report one (development file-verifier mode, older gateways).
func accountName(w protocol.Whoami) string {
	if w.Email != "" {
		return w.Email
	}
	return "user " + w.UserID
}
