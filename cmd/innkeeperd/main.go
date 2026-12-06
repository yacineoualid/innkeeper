// SPDX-License-Identifier: AGPL-3.0-only

// Command innkeeperd is the Innkeeper node agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/agent"
	"github.com/yacineoualid/innkeeper/internal/logging"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const usage = `innkeeperd is the Innkeeper node agent.

Usage:
  innkeeperd run [flags]   Run the agent (systemd starts this)
  innkeeperd facts         Print this node's facts and checks as JSON
  innkeeperd version       Print the version
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "run":
		return runAgent(args[1:])
	case "facts":
		facts := agent.CollectFacts(os.DirFS("/"))
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(facts); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		if !facts.Supported {
			return 1
		}
		return 0
	case "version":
		fmt.Println("innkeeperd", version.Get())
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "innkeeperd: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runAgent(args []string) int {
	fs := flag.NewFlagSet("innkeeperd run", flag.ContinueOnError)
	stateDir := fs.String("state-dir", agent.DefaultStateDir, "directory for the node key, certificates and cached state")
	logLevel := fs.String("log-level", "info", "log level: debug, info, warn or error")
	logFormat := fs.String("log-format", "text", "log format: text or json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	log, err := logging.New(os.Stderr, *logLevel, *logFormat)
	if err != nil {
		fmt.Fprintln(os.Stderr, "innkeeperd:", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("starting innkeeperd", "version", version.Get().String())
	if err := agent.New(agent.Config{StateDir: *stateDir}, log).Run(ctx); err != nil {
		log.Error("agent stopped", "error", err)
		return 1
	}
	return 0
}
