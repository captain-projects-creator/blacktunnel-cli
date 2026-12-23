package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BLACKTUNNEL_CONFIG_DIR", dir)
	t.Setenv("BLACKTUNNEL_GATEWAY", "")
	t.Setenv("BLACKTUNNEL_AUTHTOKEN", "")
	c, err := Load()
	if err != nil || c.AuthToken != "" {
		t.Fatal(c, err)
	}
	if c.Gateway() != DefaultGateway {
		t.Fatal(c.Gateway())
	}
	c.AuthToken = "bt_x"
	c.GatewayURL = "wss://connect.example"
	if changed, _ := EnsureDeviceID(&c); !changed || len(c.DeviceID) < 10 {
		t.Fatal(c.DeviceID)
	}
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil || got != c {
		t.Fatalf("%+v %v", got, err)
	}
	if changed, _ := EnsureDeviceID(&got); changed {
		t.Fatal("device id regenerated")
	}
	t.Setenv("BLACKTUNNEL_AUTHTOKEN", "bt_env")
	t.Setenv("BLACKTUNNEL_GATEWAY", "ws://localhost:9")
	if got.Token() != "bt_env" || got.Gateway() != "ws://localhost:9" {
		t.Fatal("env overrides ignored")
	}
	// Corrupt files are reported, not silently replaced.
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{"), 0o600)
	if _, err := Load(); err == nil {
		t.Fatal("corrupt config accepted")
	}
}

func TestValidateGatewayURL(t *testing.T) {
	ok := []string{"ws://127.0.0.1:8001", "ws://localhost:8001", "ws://[::1]:8001", "wss://connect.tunnel.blacktunnel.online", "wss://x.example/"}
	bad := []string{"http://127.0.0.1", "ws://example.com:8001", "ws://192.168.0.10:8001", "wss://u:p@x.example", "wss://x.example/path", "wss://x.example?t=1", "wss://", "::"}
	for _, u := range ok {
		if err := ValidateGatewayURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range bad {
		if ValidateGatewayURL(u) == nil {
			t.Errorf("%s accepted", u)
		}
	}
}
