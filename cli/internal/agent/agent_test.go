package agent

import (
	"testing"
	"time"
)

func TestBackoffBoundsAndGrowth(t *testing.T) {
	base, max := 500*time.Millisecond, 30*time.Second
	for attempt := 0; attempt < 40; attempt++ {
		ceil := max
		if attempt < 30 && base<<attempt < max {
			ceil = base << attempt
		}
		for i := 0; i < 200; i++ {
			d := Backoff(attempt, base, max)
			if d < base/2 || d > ceil {
				t.Fatalf("attempt %d: %v outside [%v,%v]", attempt, d, base/2, ceil)
			}
		}
	}
	// Jitter: values must vary.
	seen := map[time.Duration]bool{}
	for i := 0; i < 50; i++ {
		seen[Backoff(6, base, max)] = true
	}
	if len(seen) < 10 {
		t.Fatal("backoff has no jitter")
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(Options{LocalPort: 0, Token: "x"}); err == nil {
		t.Fatal("port 0 accepted")
	}
	if _, err := New(Options{LocalPort: 80}); err == nil {
		t.Fatal("missing token accepted")
	}
}
