package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/swarm-deploy/trace-explorer/internal/jaeger"
	"github.com/swarm-deploy/trace-explorer/internal/read"
	"github.com/swarm-deploy/trace-explorer/internal/sourcehttp"
	"github.com/swarm-deploy/trace-explorer/internal/tempo"
	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
	"go.yaml.in/yaml/v3"
	"google.golang.org/grpc"
)

type config struct {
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
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		server.Stop()
		return fmt.Errorf("serve gRPC: %w", err)
	case <-ctx.Done():
		timer := time.AfterFunc(5*time.Second, server.Stop)
		defer timer.Stop()
		server.GracefulStop()
		<-done
		return nil
	}
}
