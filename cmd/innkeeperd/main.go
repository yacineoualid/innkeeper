// SPDX-License-Identifier: AGPL-3.0-only

// Command innkeeperd is the Innkeeper node agent.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent"
	"github.com/yacineoualid/innkeeper/internal/agent/archives"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/mailfetch"
	"github.com/yacineoualid/innkeeper/internal/agent/oldcopy"
	"github.com/yacineoualid/innkeeper/internal/agent/podman"
	"github.com/yacineoualid/innkeeper/internal/logging"
	"github.com/yacineoualid/innkeeper/internal/ownfiles"
	"github.com/yacineoualid/innkeeper/internal/scan"
	"github.com/yacineoualid/innkeeper/internal/unpack"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const usage = `innkeeperd is the Innkeeper node agent.

Usage:
  innkeeperd join [--force] TOKEN   Join this server to an installation, as root. Get
                                    the token from the console's Servers page; "-"
                                    reads it from standard input
  innkeeperd run [flags]            Run the agent (systemd starts this)
  innkeeperd firewall off           Turn Innkeeper's firewall off on this server, as root,
                                    if it keeps you out
  innkeeperd facts                  Print this server's facts and checks as JSON
  innkeeperd version                Print the version
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "join":
		return join(args[1:])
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
	case "neighbours":
		// innkeeper-neighbours.service runs this at boot (ADR-0052).
		if err := agent.KeepApart(true); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd: cannot keep the projects' programs apart:", err)
			return 1
		}
		return 0
	case "container":
		// The units of container apps' services run this as root (ADR-0026).
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := podman.Main(ctx, args[1:], os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case "backup":
		// innkeeper-backup@.service runs this as a user of its own (ADR-0028).
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := backup.Main(ctx, args[1:], os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case "scan":
		// innkeeper-scan@.service runs this as a user of its own (ADR-0041).
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := scan.Main(ctx, args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case "mail-fetch":
		// The agent runs this in a sandbox, as the user of a project's mail (ADR-0061).
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := mailfetch.Main(ctx, args[1:], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case archives.Verb:
		// The agent runs this in a sandbox (ADR-0066).
		if err := archives.Main(args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case unpack.Verb:
		// The agent runs this in a project's cage (ADR-0081).
		if err := unpack.Main(args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case ownfiles.Verb:
		// The agent runs this in a project's cage (ADR-0082).
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := ownfiles.Main(ctx, args[1:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case oldcopy.Verb:
		// The agent runs this in a project's cage, or in a sandbox (ADR-0063).
		status, err := oldcopy.Main(args[1:], os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
		}
		return status
	case "rebuild":
		if err := rebuild(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
			return 1
		}
		return 0
	case "firewall":
		if len(args) != 2 || args[1] != "off" {
			fmt.Fprint(os.Stderr, "usage: innkeeperd firewall off (the console turns it on)\n")
			return 2
		}
		if err := agent.TurnFirewallOff(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd: cannot turn the firewall off:", err)
			return 1
		}
		fmt.Println("The firewall is off. It stays so until somebody chooses its settings anew in the console, on the server's page.")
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

// rebuild is for `innkeeper-core restore`, which runs it as root: it says what
// is on this server, or takes an identity from its input (ADR-0028).
func rebuild(args []string) error {
	if len(args) != 1 || args[0] != "look" && args[0] != "identity" {
		return errors.New("usage: innkeeperd rebuild look|identity (innkeeper-core restore runs these)")
	}
	if args[0] == "identity" {
		return agent.TakeIdentity(os.Stdin, agent.DefaultStateDir)
	}
	p, err := agent.Look("/", agent.DefaultStateDir)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(p)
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

	slog.SetDefault(log) // what the reconcilers say in the background goes there too

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("starting innkeeperd", "version", version.Get().String())
	if err := agent.New(agent.Config{StateDir: *stateDir}, log).Run(ctx); err != nil {
		log.Error("agent stopped", "error", err)
		return 1
	}
	return 0
}

func join(args []string) int {
	fs := flag.NewFlagSet("innkeeperd join", flag.ContinueOnError)
	stateDir := fs.String("state-dir", agent.DefaultStateDir, "directory for the node key, certificates and cached state")
	force := fs.Bool("force", false, "join again, replacing this server's current identity")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, "Usage: innkeeperd join [--force] [--state-dir DIR] TOKEN\n\n")
		fs.PrintDefaults()
	}
	// Flags may come before or after the token.
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(rest) != 1 {
		fs.Usage()
		return 2
	}
	token := rest[0]
	if token == "-" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(os.Stderr, "innkeeperd: no token on standard input")
			return 2
		}
		token = line
	}
	if os.Geteuid() != 0 && *stateDir == agent.DefaultStateDir {
		fmt.Fprintln(os.Stderr, "innkeeperd: join must run as root: sudo innkeeperd join TOKEN")
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	facts := agent.CollectFacts(os.DirFS("/"))
	id, err := agent.Join(ctx, strings.TrimSpace(token), agent.JoinOptions{StateDir: *stateDir, Force: *force, Facts: facts})
	if err != nil {
		fmt.Fprintln(os.Stderr, "innkeeperd:", err)
		return 1
	}
	fmt.Printf("Joined the installation as %s (node %s).\n", facts.Hostname, id.NodeID)
	startService(ctx, *stateDir)
	for _, p := range facts.Problems {
		fmt.Println("Warning:", p)
	}
	return 0
}

// startService enables and starts the agent's systemd service after a join
// into the default state directory. A running agent notices the new
// identity by itself.
func startService(ctx context.Context, stateDir string) {
	const hint = "Start the agent with: systemctl enable --now innkeeperd"
	if stateDir != agent.DefaultStateDir {
		fmt.Println(hint)
		return
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		fmt.Println(hint)
		return
	}
	out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", "innkeeperd.service").CombinedOutput()
	if err != nil {
		fmt.Printf("Could not start the agent: %v: %s\n%s\n", err, strings.TrimSpace(string(out)), hint)
		return
	}
	fmt.Println("The agent is running and connects within a few seconds.")
}
