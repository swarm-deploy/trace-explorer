// Command trace-explorer provides the Trace Explorer entry point.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

var version = "dev"

const usage = "Usage: trace-explorer --config FILE | --version | --help"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	var path string
	switch {
	case len(args) == 2 && args[0] == "--config":
		path = args[1]
	case len(args) == 1 && strings.HasPrefix(args[0], "--config="):
		path = strings.TrimPrefix(args[0], "--config=")
	}
	if path != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cfg, err := loadConfig(path)
		if err == nil {
			err = serve(ctx, cfg)
		}
		if err != nil {
			slog.New(slog.NewTextHandler(stderr, nil)).ErrorContext(ctx, "trace explorer stopped", "error", err)
			return 1
		}
		return 0
	}
	out, message, code := stderr, usage, 2
	if len(args) == 1 {
		switch args[0] {
		case "--version":
			out, message, code = stdout, "trace-explorer "+version, 0
		case "--help", "-h":
			out, code = stdout, 0
		}
	}

	if _, err := fmt.Fprintln(out, message); err != nil {
		return 1
	}
	return code
}
