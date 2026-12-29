package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/jaeger"
	"github.com/swarm-deploy/trace-explorer/internal/mcpserver"
	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	"github.com/swarm-deploy/trace-explorer/internal/tempo"
	"github.com/swarm-deploy/trace-explorer/internal/webui"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"go.yaml.in/yaml/v3"
	"google.golang.org/grpc"
)

type httpConfig struct {
	Enabled bool   `yaml:"enabled"`
	Address string `yaml:"address"`
}

type config struct {
	MCP  httpConfig `yaml:"mcp"`
	UI   httpConfig `yaml:"ui"`
	GRPC struct {
		Address string `yaml:"address"`
	} `yaml:"grpc"`
	Datasource struct {
		Provider string `yaml:"provider"`
		Endpoint string `yaml:"endpoint"`
	} `yaml:"datasource"`
}

func loadConfig(path string) (config, error) {
	var cfg config
	f, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("open config: %w", err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if dec.Decode(&cfg) != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		return cfg, errors.New("invalid config: expected one YAML document with known fields")
	}
	if cfg.GRPC.Address == "" {
		return cfg, errors.New("grpc.address is required")
	}
	if cfg.MCP.Enabled && cfg.MCP.Address == "" {
		cfg.MCP.Address = "127.0.0.1:8080"
	}
	if cfg.UI.Enabled && cfg.UI.Address == "" {
		cfg.UI.Address = "127.0.0.1:8081"
	}
	return cfg, nil
}

func serve(ctx context.Context, cfg config) error {
	client, err := sourcehttp.New(cfg.Datasource.Endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	var src read.Source
	switch cfg.Datasource.Provider {
	case "jaeger":
		src = jaeger.New(client)
	case "tempo":
		src = tempo.New(client)
	default:
		return errors.New("unsupported datasource.provider")
	}
	service := read.New(src)
	listener, err := net.Listen("tcp", cfg.GRPC.Address)
	if err != nil {
		return fmt.Errorf("listen gRPC: %w", err)
	}
	defer func() { _ = listener.Close() }()
	server := grpc.NewServer(grpc.MaxRecvMsgSize(64<<10), grpc.MaxSendMsgSize(read.MaxResponseBytes), grpc.ConnectionTimeout(10*time.Second))
	pb.RegisterTraceReadServiceServer(server, service)
	var httpServers []*http.Server
	done := make(chan error, 3)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var draining sync.WaitGroup
		for _, srv := range httpServers {
			draining.Go(func() {
				if err := srv.Shutdown(shutdown); err != nil {
					_ = srv.Close()
				}
			})
		}
		timer := time.AfterFunc(5*time.Second, server.Stop)
		defer timer.Stop()
		server.GracefulStop()
		draining.Wait()
	}()

	startHTTP := func(name, address string, handler http.Handler) error {
		ln, err := net.Listen("tcp", address)
		if err != nil {
			return fmt.Errorf("listen %s: %w", name, err)
		}
		srv := &http.Server{
			Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
			WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		}
		httpServers = append(httpServers, srv)
		workers.Go(func() { done <- fmt.Errorf("%s: %w", name, srv.Serve(ln)) })
		return nil
	}
	if cfg.MCP.Enabled {
		if err := startHTTP("MCP", cfg.MCP.Address, mcpserver.Handler(service)); err != nil {
			return err
		}
	}
	if cfg.UI.Enabled {
		handler, err := webui.Handler(service)
		if err != nil {
			return fmt.Errorf("prepare UI: %w", err)
		}
		if err := startHTTP("UI", cfg.UI.Address, handler); err != nil {
			return err
		}
	}
	workers.Go(func() { done <- server.Serve(listener) })
	select {
	case err := <-done:
		return fmt.Errorf("trace transport stopped: %w", err)
	case <-ctx.Done():
		return nil
	}
}
