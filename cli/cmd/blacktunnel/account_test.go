package main

import (
	"testing"

	"github.com/blacktunnel/gateway/pkg/protocol"
)

func TestAccountName(t *testing.T) {
	if got := accountName(protocol.Whoami{UserID: "1", Email: "me@example.test"}); got != "me@example.test" {
		t.Fatalf("got %q", got)
	}
	if got := accountName(protocol.Whoami{UserID: "1"}); got != "user 1" {
		t.Fatalf("got %q", got)
	}
}
