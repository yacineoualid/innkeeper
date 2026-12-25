// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	_ "embed" // for the installer
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/cage"
)

// Laravel from the catalogue (ADR-0027, decision 9). Its folder public is the
// site's document root. The rest of it, with its settings and passwords, is
// beside that, in the site's folder, where the web servers do not look. So
// there are many folders to put in place, and not one: the rest goes first,
// and public, which needs it, last and in one step.

//go:embed laravel-install.sh
var laravelInstaller string

// laravelApp is where the installer prepares all but public, in
// installFolder.
const laravelApp = "app"

// maxAppEntries is more than Laravel has files and folders at its top.
const maxAppEntries = 200

func laravelService(generation int64, spec *agentv1.AppInstallationSpec) cage.Service {
	folder := path.Join(siteFolder(spec), installFolder)
	return cage.Service{
		Command: laravelInstaller,
		Folder:  folder,
		Env: map[string]string{
			"PATH":                   runtimes.Bin(installRuntime(spec)) + ":" + cage.DefaultPath,
			"INNKEEPER_INSTALLATION": strconv.FormatInt(generation, 10),
			"COMPOSER_PHAR":          runtimes.Composer,
			"APP_ROOT":               folder,
			"APP_NAME":               spec.GetSite(),
			"APP_URL":                spec.GetUrl(),
			"DB_NAME":                spec.GetDatabase(),
			"DB_USER":                spec.GetDatabaseUser(),
			"DB_PASSWORD":            spec.GetDatabasePassword().GetValue(),
		},
	}
}

// ensureLaravelFolder makes the folder that Laravel is prepared in, which is
// the account's alone, and in it the document root to be, as a site has it.
func (i *installations) ensureLaravelFolder(dir, uid, web int) error {
	staging, err := i.sites.ensureDir(dir, installFolder, 0o700, uid, uid)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(staging) }()
	public, err := i.sites.ensureDir(staging, "public", publicMode, uid, web)
	if err != nil {
		return err
	}
	return unix.Close(public)
}

// alone reports whether a site's folder has nothing but its document root,
// and what an installation prepares.
func alone(dir int) (bool, error) {
	names, err := namesIn(dir, ".", 10)
	if err != nil {
		return false, fmt.Errorf("read the site's folder: %w", err)
	}
	for _, n := range names {
		if n != "public" && n != installFolder {
			return false, nil
		}
	}
	return true, nil
}

// namesIn returns the names in a folder in dir, at most n and one more.
func namesIn(dir int, folder string, n int) ([]string, error) {
	fd, err := unix.Openat(dir, folder, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), folder)
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(n + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return names, nil
}

// placeLaravel moves a prepared Laravel into the site. again is set if an
// earlier try was cut short: part of the app may be there then.
func (i *installations) placeLaravel(dir int, spec *agentv1.AppInstallationSpec, again bool) error {
	staging, err := unix.Openat(dir, installFolder, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil // all of it was moved
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", installFolder, err)
	}
	defer func() { _ = unix.Close(staging) }()
	// Swapped already, the folder has the new site's page and no app.
	prepared, err := hasFile(staging, "public", "index.php")
	if err != nil {
		return err
	}
	if prepared {
		check := free
		if again {
			check = untouched
		}
		if ok, err := check(dir, spec); err != nil {
			return err
		} else if !ok {
			return errSiteNotEmpty
		}
		if err := moveEntries(staging, laravelApp, dir); err != nil {
			return err
		}
		if err := i.openStorage(dir, int(spec.GetUid())); err != nil {
			return err
		}
		if err := i.sites.labelPrepared(staging, "public"); err != nil {
			return err
		}
		if err := unix.Renameat2(staging, "public", dir, "public", unix.RENAME_EXCHANGE); err != nil {
			return err
		}
	}
	removeOldPage(staging, "public")
	_ = unix.Unlinkat(dir, installFolder, unix.AT_REMOVEDIR)
	return nil
}

// moveEntries moves what is in a folder in from to the open folder to, and
// removes the folder. It takes the place of nothing.
func moveEntries(from int, folder string, to int) error {
	names, err := namesIn(from, folder, maxAppEntries)
	if errors.Is(err, unix.ENOENT) {
		return nil // moved before
	}
	if err != nil {
		return err
	}
	if len(names) > maxAppEntries {
		return fmt.Errorf("the app has more than %d files and folders at its top", maxAppEntries)
	}
	src, err := unix.Openat(from, folder, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(src) }()
	for _, n := range names {
		err := unix.Renameat2(src, n, to, n, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EEXIST) {
			return errSiteNotEmpty
		}
		if err != nil {
			return fmt.Errorf("move %s: %w", n, err)
		}
	}
	return unix.Unlinkat(from, folder, unix.AT_REMOVEDIR)
}

// openStorage lets the web server read what the app publishes in
// storage/app/public, which the site's settings lead /storage to (webstack).
// The web servers' group may only pass through the folders above it.
func (i *installations) openStorage(dir, uid int) error {
	web, err := i.webGroup()
	if err != nil {
		return err
	}
	parent := dir
	for _, step := range []struct {
		name string
		mode uint32
	}{{"storage", sitesDirMode}, {"app", sitesDirMode}, {"public", publicMode}} {
		next, err := i.sites.ensureDir(parent, step.name, step.mode, uid, web)
		if parent != dir {
			_ = unix.Close(parent)
		}
		if err != nil {
			return err
		}
		parent = next
	}
	return unix.Close(parent)
}
