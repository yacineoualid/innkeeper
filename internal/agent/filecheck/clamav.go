// SPDX-License-Identifier: AGPL-3.0-only

package filecheck

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

const (
	// SignaturesService gets ClamAV's signatures, which are in signaturesDir.
	SignaturesService = "innkeeper-signatures.service"
	signaturesDir     = "var/lib/innkeeper/clamav"
	freshclamConf     = "etc/innkeeper/freshclam.conf"
	// signaturesEvery is how old they may get before new ones are asked for: the makers want
	// it no more often than that.
	signaturesEvery = 20 * time.Hour
	// distrosService is the one of Ubuntu's package, which would load them all day.
	distrosService = "clamav-freshclam.service"
)

// ClamAV looks for viruses, where somebody turned that on.
type ClamAV struct {
	// Root is where the file system starts.
	Root  string
	Run   webstack.Runner
	Owner func() (uid, gid int, err error)
	Chown func(name string, uid, gid int) error
	Now   func() time.Time
}

func (c *ClamAV) path(names ...string) string {
	return filepath.Join(append([]string{c.Root}, names...)...)
}

// Install puts ClamAV in place, and gets its signatures.
func (c *ClamAV) Install(ctx context.Context) error {
	for _, tool := range []string{"clamscan", "freshclam"} {
		if _, err := os.Stat(c.path("usr/bin", tool)); errors.Is(err, fs.ErrNotExist) {
			if err := c.packages(ctx); err != nil {
				return fmt.Errorf("install ClamAV: %w", err)
			}
			break
		}
	}
	uid, gid, err := c.Owner()
	if err != nil {
		return err
	}
	dir := c.path(signaturesDir)
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { //nolint:gosec // they are no secret
		return err
	}
	if err := errors.Join(os.Chmod(dir, 0o755), c.Chown(dir, uid, gid)); err != nil { //nolint:gosec // as above
		return err
	}
	const conf = `# Innkeeper writes this file. innkeeper-signatures.service reads it.
DatabaseDirectory /signatures
DatabaseMirror database.clamav.net
DNSDatabaseInfo current.cvd.clamav.net
# To load them once more would take a gigabyte. They are signed.
TestDatabases no
`
	if err := sysfile.Write(c.path(freshclamConf), []byte(conf), 0o644); err != nil {
		return err
	}
	return c.Refresh(ctx)
}

func (c *ClamAV) packages(ctx context.Context) error {
	if _, err := os.Stat(c.path("usr/bin/apt-get")); err != nil {
		// AlmaLinux ships EPEL's release package in its own signed repository.
		if err := c.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "epel-release"); err != nil {
			return err
		}
		return c.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "--setopt=install_weak_deps=False", "clamav", "clamav-freshclam")
	}
	// Ubuntu's package starts a service that stays, and loads all signatures to try them.
	unit := c.path("etc/systemd/system", distrosService)
	if err := os.Symlink("/dev/null", unit); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	if err := c.Run.Run(ctx, env, "apt-get", "update", "-q"); err != nil {
		return err
	}
	return c.Run.Run(ctx, env, "apt-get", "install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "clamav", "clamav-freshclam")
}

// Refresh gets new signatures if it is time for that.
func (c *ClamAV) Refresh(ctx context.Context) error {
	if at := c.Signatures(); !at.IsZero() && c.Now().Sub(at).Abs() < signaturesEvery {
		return nil
	}
	if err := c.Run.Run(ctx, nil, "systemctl", "start", SignaturesService); err != nil {
		return fmt.Errorf("get ClamAV's signatures: %w", err)
	}
	if c.Signatures().IsZero() {
		return errors.New("ClamAV's signatures did not come")
	}
	return nil
}

// Signatures is when somebody last asked for signatures, and got an answer; zero without any.
func (c *ClamAV) Signatures() time.Time {
	var at time.Time
	files, _ := os.ReadDir(c.path(signaturesDir))
	some := false
	for _, f := range files {
		ext := filepath.Ext(f.Name())
		some = some || strings.HasPrefix(f.Name(), "main.") && (ext == ".cvd" || ext == ".cld")
		// It writes this file each time, also if there is nothing new.
		if fi, err := f.Info(); err == nil && fi.Mode().IsRegular() && (f.Name() == "freshclam.dat" || ext == ".cvd" || ext == ".cld") && fi.ModTime().After(at) {
			at = fi.ModTime()
		}
	}
	if !some {
		return time.Time{}
	}
	return at
}

// Remove deletes the signatures. The packages stay, as somebody else may use them.
func (c *ClamAV) Remove() error {
	return errors.Join(os.RemoveAll(c.path(signaturesDir)), removeIfThere(c.path(freshclamConf)))
}

func removeIfThere(name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
