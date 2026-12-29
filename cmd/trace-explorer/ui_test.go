package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUIConfig(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"services":["checkout"]}`)
	}))
	defer source.Close()
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()

	for _, block := range []string{"", "ui: {enabled: false, address: '" + occupied.Addr().String() + "'}"} {
		cfg := configFor(t, source.URL, block)
		if cfg.UI.Enabled {
			t.Fatal("enabled UI without opt-in")
		}
		start(t, cfg)
	}

	cfg := configFor(t, source.URL, "ui: {enabled: true}\nmcp: {enabled: true, address: '"+address(t)+"'}")
	if !cfg.UI.Enabled || cfg.UI.Address != "127.0.0.1:8081" {
		t.Fatal(cfg.UI)
	}
	cfg.UI.Address = occupied.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	// A Go-only checkout rejects the enabled UI before it can bind. With
	// the bundle built, the occupied address must fail at the listener.
	err = serve(ctx, cfg)
	var op *net.OpError
	if (!errors.Is(err, fs.ErrNotExist) && !errors.As(err, &op)) || !strings.Contains(err.Error(), "UI") {
		t.Fatal("expected UI startup failure", err)
	}
	for _, addr := range []string{cfg.GRPC.Address, cfg.MCP.Address} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal("listener leaked after UI startup failure", err)
		}
		_ = l.Close()
	}
}
