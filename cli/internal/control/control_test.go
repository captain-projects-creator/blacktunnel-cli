package control

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fake struct{}

func (fake) StatusJSON() any { return map[string]string{"state": "ONLINE"} }

func TestStartDiscoverStop(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, 5173, fake{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts, err := Discover(dir)
	if err != nil || len(ts) != 1 || ts[0].Info.LocalPort != 5173 {
		t.Fatalf("%+v %v", ts, err)
	}
	if err := Stop(ts[0]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.StopRequested():
	case <-time.After(2 * time.Second):
		t.Fatal("stop not delivered")
	}
	s.Close()
	if _, err := os.Stat(filepath.Join(RunDir(dir), s.Info.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("state file not removed")
	}
}

func TestAuthRequired(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, 1, fake{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &http.Client{Timeout: 2 * time.Second}
	for name, mod := range map[string]func(*http.Request){
		"no secret":    func(r *http.Request) {},
		"wrong secret": func(r *http.Request) { r.Header.Set(SecretHeader, "00") },
		"browser origin": func(r *http.Request) {
			r.Header.Set(SecretHeader, s.Info.Secret)
			r.Header.Set("Origin", "http://evil.example")
		},
		"rebinding host": func(r *http.Request) { r.Header.Set(SecretHeader, s.Info.Secret); r.Host = "evil.example" },
	} {
		req, _ := http.NewRequest("POST", "http://"+s.Info.Addr+"/v1/stop", nil)
		mod(req)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	select {
	case <-s.StopRequested():
		t.Fatal("unauthenticated stop succeeded")
	default:
	}
}

func TestDiscoverRemovesStaleFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(RunDir(dir), 0o700)
	stale := filepath.Join(RunDir(dir), "dead.json")
	os.WriteFile(stale, []byte(`{"id":"dead","addr":"127.0.0.1:1","secret":"x"}`), 0o600)
	os.WriteFile(filepath.Join(RunDir(dir), "junk.json"), []byte(`nope`), 0o600)
	ts, err := Discover(dir)
	if err != nil || len(ts) != 0 {
		t.Fatal(ts, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale file kept")
	}
}
