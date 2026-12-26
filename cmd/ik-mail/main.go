// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-mail stands beside Postfix (ADR-0037): it says which domains and
// addresses there are, sees who sends, and signs what goes out.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/maild"
	"github.com/yacineoualid/innkeeper/internal/mailreport"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func main() {
	c := maild.Config{Log: slog.New(slog.NewJSONHandler(os.Stderr, nil))}
	flags := flag.NewFlagSet("ik-mail", flag.ExitOnError)
	flags.StringVar(&c.File, "known", maild.File, "file with what it knows, which the agent writes")
	flags.StringVar(&c.Dir, "sockets", maild.Dir, "directory for its sockets")
	flags.StringVar(&c.Judge, "rspamd", maild.JudgeSocket, "socket of Rspamd")
	flags.StringVar(&c.Learn, "learn", filepath.Join(maild.LearnDir, maild.LearnName), "socket for messages to learn from")
	flags.StringVar(&c.Reports, "reports", mailreport.Dir, "folder for other providers' reports")
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("ik-mail", version.Version)
		return
	}
	// Its sockets get the folder's group, and nobody else gets at them.
	syscall.Umask(0o117)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := maild.Run(ctx, c)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ik-mail: %v\n", err)
		os.Exit(1)
	}
}
