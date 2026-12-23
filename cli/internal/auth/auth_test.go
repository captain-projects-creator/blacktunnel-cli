package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const tok = "bt_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

func TestWellFormedAndMask(t *testing.T) {
	if len(tok) != 46 || !WellFormed(tok) {
		t.Fatal("valid token rejected")
	}
	for _, bad := range []string{"", "bt_", tok + "x", "xx" + tok[2:], strings.Replace(tok, "a", "!", 1)} {
		if WellFormed(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if m := Mask(tok); strings.Contains(m, tok[9:]) || !strings.HasPrefix(m, "bt_") {
		t.Fatal(m)
	}
}

func TestWhoami(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent/whoami" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"user_id":"u1","token_id":"t1","protocol_version":1}`))
	}))
	defer srv.Close()
	gw := "ws" + strings.TrimPrefix(srv.URL, "http")
	w, err := Whoami(context.Background(), gw, tok)
	if err != nil || w.UserID != "u1" {
		t.Fatal(w, err)
	}
	if _, err := Whoami(context.Background(), gw, "bt_wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
}
