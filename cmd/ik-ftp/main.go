// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-ftp speaks FTP with encryption for the projects' FTP accounts (ADR-0062). systemd
// starts it with the first connection, and gives it the ports that it listens at.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/ftpd"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/version"
)

func main() {
	c := ftpd.Config{Log: slog.New(slog.NewJSONHandler(os.Stderr, nil))}
	flags := flag.NewFlagSet("ik-ftp", flag.ExitOnError)
	flags.StringVar(&c.Dir, "settings", ftp.Dir, "folder with its settings and certificate, which the agent writes")
	flags.StringVar(&c.Agent, "agent", filepath.Join(ftp.RunDir, ftp.Socket), "socket of the agent")
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("ik-ftp", version.Version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := listen(&c)
	if err == nil {
		err = ftpd.Run(ctx, c)
	}
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ik-ftp: %v\n", err)
		os.Exit(1)
	}
}

// listen takes the sockets that systemd opened (sd_listen_fds(3)).
func listen(c *ftpd.Config) error {
	n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	if pid, _ := strconv.Atoi(os.Getenv("LISTEN_PID")); pid != os.Getpid() || n <= 0 || n > 16 {
		return fmt.Errorf("systemd gave it no ports: start innkeeper-ftp.socket")
	}
	for fd := 3; fd < 3+n; fd++ {
		f := os.NewFile(uintptr(fd), "port "+strconv.Itoa(fd))
		l, err := net.FileListener(f)
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("take a port from systemd: %w", err)
		}
		if a, ok := l.Addr().(*net.TCPAddr); ok && a.Port == ftp.PortTLS {
			c.Implicit = l
		} else {
			c.Explicit = l
		}
	}
	return nil
}
