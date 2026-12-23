// Package config stores the CLI's settings: auth token, gateway URL and device id.
//
// Location: <UserConfigDir>/blacktunnel/config.json (Windows: %APPDATA%\blacktunnel).
// Override the directory with BLACKTUNNEL_CONFIG_DIR. The file is written
// atomically with owner-only permissions (mode bits are best effort on Windows,
// where the per-user profile ACL applies).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// DefaultGateway is the agent endpoint used when none is configured.
// Development builds use the loopback gateway; release builds set it with
//
//	-ldflags "-X github.com/blacktunnel/cli/internal/config.DefaultGateway=wss://connect.blacktunnel.online"
//
// (see scripts/release/build-release.sh). It is validated like any other gateway URL.
var DefaultGateway = "ws://127.0.0.1:8001"

// Config is the persisted CLI configuration.
type Config struct {
	AuthToken  string `json:"authtoken,omitempty"`
	GatewayURL string `json:"gateway_url,omitempty"`
	DeviceID   string `json:"device_id,omitempty"`
}

// Dir returns the configuration directory.
func Dir() (string, error) {
	if d := os.Getenv("BLACKTUNNEL_CONFIG_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "blacktunnel"), nil
}

// Path returns the config file path.
func Path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

// Load reads the config; a missing file yields an empty config.
func Load() (Config, error) {
	var c Config
	p, err := Path()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config %s is corrupt: %w", p, err)
	}
	return c, nil
}

// Save writes the config atomically.
func Save(c Config) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// Gateway returns the effective gateway URL: env BLACKTUNNEL_GATEWAY, config, default.
func (c Config) Gateway() string {
	if v := os.Getenv("BLACKTUNNEL_GATEWAY"); v != "" {
		return v
	}
	if c.GatewayURL != "" {
		return c.GatewayURL
	}
	return DefaultGateway
}

// Token returns the effective token: env BLACKTUNNEL_AUTHTOKEN, then config.
func (c Config) Token() string {
	if v := os.Getenv("BLACKTUNNEL_AUTHTOKEN"); v != "" {
		return v
	}
	return c.AuthToken
}

// EnsureDeviceID creates and persists a random device id if missing.
func EnsureDeviceID(c *Config) (bool, error) {
	if c.DeviceID != "" {
		return false, nil
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return false, err
	}
	c.DeviceID = "dev_" + hex.EncodeToString(b)
	return true, nil
}

// ValidateGatewayURL accepts ws:// or wss:// URLs without credentials, path or query.
// Plain ws:// is accepted only for loopback hosts, so tokens never cross a network unencrypted.
func ValidateGatewayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return errors.New("gateway URL must start with ws:// or wss://")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Hostname() == "" {
		return errors.New("gateway URL must be scheme://host[:port] only")
	}
	if u.Scheme == "ws" && !isLoopback(u.Hostname()) {
		return errors.New("unencrypted ws:// is only allowed for loopback gateways; use wss://")
	}
	return nil
}

func isLoopback(h string) bool {
	h = strings.ToLower(h)
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")
}
