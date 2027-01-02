// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-update installs a newer version of Innkeeper on a server and goes
// back if that does not go well (ADR-0033). The agent starts it, and the
// installer checks signatures with it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/updater"
	"github.com/yacineoualid/innkeeper/internal/updater/signature"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const usage = `ik-update installs a newer version of Innkeeper on this server.

Usage:
  ik-update start VERSION         Install a version, such as 0.2.0, in the background
  ik-update status                Print how far the last update is, as JSON
  ik-update verify DIR [VERSION]  Check that Innkeeper's release workflow signed the
                                  SHA256SUMS in a folder, for a version or any
  ik-update verify-holes DIR      Check that Innkeeper's workflow signed the list of
                                  known holes in a folder (holes.json.gz)
  ik-update version               Print the version

systemd starts "ik-update run".
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2) //nolint:gocritic // nothing is left to do
		}
		fmt.Fprintln(os.Stderr, "ik-update:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("wrong arguments")

func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	command, args := args[0], args[1:]
	switch {
	case command == "version" && len(args) == 0:
		fmt.Fprintln(stdout, "ik-update", version.Get().Version)
		return nil
	case command == "status" && len(args) == 0:
		return status(stdout)
	case command == "verify" && (len(args) == 1 || len(args) == 2):
		return verify(append(args, "")[:2])
	case command == "verify-holes" && len(args) == 1:
		return verifyHoles(args[0])
	case command == "start" && len(args) == 1:
		return start(ctx, args[0])
	case command == "run" && len(args) == 0:
		return update(ctx)
	}
	return errUsage
}

func status(stdout io.Writer) error {
	st, ok, err := state.Read(state.Dir)
	if err != nil || !ok {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s\n", b)
	return err
}

func verify(args []string) error {
	c, files, err := signed(args[0], signature.Sums, signature.Bundle)
	if err != nil {
		return err
	}
	return signature.Check(files[0], files[1], args[1], c.VerificationKeys(updater.KeysCache))
}

// verifyHoles is for the control plane, which does not run as root. What Sigstore says of its keys today is kept
// beside the list then.
func verifyHoles(dir string) error {
	c, files, err := signed(dir, holes.File, holes.Signature)
	if err != nil {
		return err
	}
	return signature.CheckHoles(files[0], files[1], c.VerificationKeys(filepath.Join(dir, "keys")))
}

// signed reads the settings, and a file with its signature.
func signed(dir, name, bundle string) (updater.Config, [2][]byte, error) {
	var files [2][]byte
	c, err := updater.ReadConfig(updater.ConfigFile, 0)
	if err != nil {
		return c, files, err
	}
	for i, name := range []string{name, bundle} {
		if files[i], err = os.ReadFile(filepath.Join(dir, name)); err != nil { //nolint:gosec // named by who runs it
			return c, files, err
		}
	}
	return c, files, nil
}

// start has the service carry out an update.
func start(ctx context.Context, v string) error {
	if os.Geteuid() != 0 {
		return errors.New("only root can update Innkeeper")
	}
	switch said, _ := exec.CommandContext(ctx, "systemctl", "is-active", state.Unit).Output(); string(said) { //nolint:gosec // a constant
	case "inactive\n", "failed\n":
	default:
		return errors.New("an update goes on already")
	}
	if err := updater.Begin(state.Dir, v, version.Version); err != nil {
		return err
	}
	if said, err := exec.CommandContext(ctx, "systemctl", "start", "--no-block", state.Unit).CombinedOutput(); err != nil { //nolint:gosec // a constant
		return fmt.Errorf("the service did not start: %w: %s", err, said)
	}
	return nil
}

func update(ctx context.Context) error {
	f, err := os.OpenFile(state.Log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "\nik-update %s, %s\n", version.Version, time.Now().UTC().Format(time.RFC3339))
	return updater.New(updater.NewHost(f), slog.New(slog.NewTextHandler(os.Stderr, nil))).Run(ctx)
}
