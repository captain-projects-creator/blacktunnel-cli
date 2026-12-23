// Package auth reads, validates and checks agent tokens. Tokens are never
// printed or logged; only Mask(token) may be shown.
package auth

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/blacktunnel/gateway/pkg/protocol"
	"golang.org/x/term"
)

// Errors.
var (
	ErrMalformed    = errors.New("that does not look like a BLACKTUNNEL token (expected bt_...)")
	ErrUnauthorized = errors.New("the gateway rejected this token (invalid, revoked or expired)")
)

// WellFormed checks token syntax ("bt_" + 43 base64url characters).
func WellFormed(tok string) bool {
	if !strings.HasPrefix(tok, "bt_") || len(tok) != 46 {
		return false
	}
	for _, c := range tok[3:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Mask returns a non-secret display form.
func Mask(tok string) string {
	if len(tok) < 9 {
		return "(none)"
	}
	return tok[:9] + "…"
}

// Prompt reads a token without echo when in is a terminal.
func Prompt(in *os.File, out io.Writer) (string, error) {
	fmt.Fprint(out, "Paste your BLACKTUNNEL auth token (input hidden): ")
	var (
		b   []byte
		err error
	)
	if term.IsTerminal(int(in.Fd())) {
		b, err = term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(out)
	} else {
		var line string
		line, err = bufio.NewReader(in).ReadString('\n')
		if errors.Is(err, io.EOF) && line != "" {
			err = nil
		}
		b = []byte(line)
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Whoami asks the gateway who owns tok. gatewayURL is ws:// or wss://.
func Whoami(ctx context.Context, gatewayURL, tok string) (protocol.Whoami, error) {
	var w protocol.Whoami
	u, err := url.Parse(gatewayURL)
	if err != nil {
		return w, err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	u.Path = protocol.WhoamiPath
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return w, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return w, fmt.Errorf("cannot reach gateway %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return w, ErrUnauthorized
	case http.StatusTooManyRequests:
		return w, errors.New("too many attempts; wait a moment and retry")
	default:
		return w, fmt.Errorf("gateway returned %s", resp.Status)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&w)
	return w, err
}
