// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-filter looks for attacks in the requests that innkeeper-edge shows it
// (ADR-0040, decision 8). It runs beside the edge as a user of its own, without the network.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/filter"
	"github.com/yacineoualid/innkeeper/internal/filterlist"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func main() {
	flags := flag.NewFlagSet("ik-filter", flag.ExitOnError)
	dir := flags.String("lists", filterlist.Dir, "folder for the lists of what looked like an attack")
	socket := flags.String("socket", "", "socket to listen at, where systemd gives none")
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("ik-filter", version.Version)
		return
	}
	// The sites come first: at most half of the processors, and less memory than the unit
	// allows.
	runtime.GOMAXPROCS(max(1, runtime.NumCPU()/2))
	debug.SetMemoryLimit(192 << 20)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, *dir, *socket)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ik-filter: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir, socket string) error {
	l, err := listener(ctx, socket)
	if err != nil {
		return err
	}
	return filter.NewServer(dir, slog.New(slog.NewJSONHandler(os.Stderr, nil))).Serve(ctx, l)
}

// listener is the socket that systemd made, or one of our own.
func listener(ctx context.Context, socket string) (net.Listener, error) {
	if socket != "" {
		var c net.ListenConfig
		return c.Listen(ctx, "unix", socket)
	}
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("systemd gave no socket: start innkeeper-filter.socket")
	}
	f := os.NewFile(3, "socket")
	defer func() { _ = f.Close() }()
	return net.FileListener(f)
}
