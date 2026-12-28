// Command trace-explorer provides the Trace Explorer entry point.
package main

import (
	"fmt"
	"io"
	"os"
)

var version = "dev"

const usage = "Usage: trace-explorer [--version | --help]"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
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
