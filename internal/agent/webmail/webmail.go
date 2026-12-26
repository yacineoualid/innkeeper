// SPDX-License-Identifier: AGPL-3.0-only

// Package webmail puts Roundcube in place, one copy of its files for the server, and what
// each project's own is in folders of its own (ADR-0039). The web stack runs it, with a
// PHP-FPM and a user for each project.
package webmail

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/yacineoualid/innkeeper/internal/agent/pinned"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// roundcube is the pinned release. Its makers publish the sum, and its signature was
// checked against their key (F3E4 C04B B3DB 5D42 15C4 5F7F 5AB2 BAA1 41C4 F7D5) when it
// was pinned, on 2026-12-26.
var roundcube = pinned.Release{
	Version: "1.7.7",
	URL:     "https://github.com/roundcube/roundcubemail/releases/download/1.7.7/roundcubemail-1.7.7-complete.tar.gz",
	Sum:     "cc9358a27cda7b3e62c4b6758897bc0f132fe58420d02b2e842be7e10a1dd3fb",
}

// Where webmail lives; the web stack has the same.
const (
	// Dir holds Roundcube and what signs people in, read-only to everyone but root.
	Dir  = "/usr/share/innkeeper/webmail"
	code = Dir + "/roundcube"
	// DataDir is root's, and has a folder for each project. In it are those that the
	// project's webmail writes: its mailboxes' settings and contacts, its sessions, and
	// what it needs for a moment.
	DataDir = "/var/lib/innkeeper/webmail"
	// ConfDir is root's, and has a file for each project that its webmail reads.
	ConfDir = "/etc/innkeeper/webmail"
	// RunDir is root's, on tmpfs, and has a folder with tickets for each project.
	RunDir = "/run/innkeeper/webmail"
)

//go:embed files
var files embed.FS

// plugins are those of Roundcube's that are used. Nobody can turn on what is not there.
var plugins = []string{"archive", "zipdownload", "managesieve", "filesystem_attachments", "jqueryui"}

// Project is one whose domains have webmail.
type Project struct {
	Account string
	UID     uint32
	// Boxes are the IDs of its mailboxes, by their addresses.
	Boxes map[string]string
}

// Installer puts webmail in place.
type Installer struct {
	pinned.Files
	// release is Roundcube's; zero means the pinned one. Tests set it.
	release pinned.Release

	mu sync.Mutex
}

// New returns the Installer for a real server.
func New() *Installer { return &Installer{Files: pinned.Files{Root: "/"}} }

// Ensure makes sure that Roundcube is there, and each project's folders and settings. It
// removes what projects have that are not among them, and what mailboxes left that are
// gone.
func (i *Installer) Ensure(ctx context.Context, projects []Project) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(projects) > 0 {
		if err := i.roundcube(ctx); err != nil {
			return fmt.Errorf("roundcube: %w", err)
		}
	}
	keep := map[string]bool{}
	for _, p := range projects {
		if err := i.project(p); err != nil {
			return fmt.Errorf("the webmail of %s: %w", p.Account, err)
		}
		keep[p.Account] = true
	}
	return i.clean(keep)
}

// needless reports whether a file of Roundcube's is not needed on a server: what installs
// it, what changes it from the command line, and plugins that nobody uses.
func needless(name string) bool {
	for _, d := range []string{"installer", "bin", "docs", "temp", "logs", "SQL/mysql", "SQL/postgres"} {
		if name == d || strings.HasPrefix(name, d+"/") {
			return true
		}
	}
	switch name {
	case "public_html/installer.php", "SQL/mysql.initial.sql", "SQL/postgres.initial.sql", "config/config.inc.php.sample":
		return true
	}
	rest, ok := strings.CutPrefix(name, "plugins/")
	if !ok {
		return false
	}
	plugin, _, _ := strings.Cut(rest, "/")
	for _, p := range plugins {
		if p == plugin {
			return false
		}
	}
	return true
}

func (i *Installer) roundcube(ctx context.Context) error {
	if err := i.Unpack(ctx, i.release.Or(roundcube), code, needless); err != nil {
		return err
	}
	for src, dst := range map[string]string{
		"config.inc.php":                code + "/config/config.inc.php",
		"plugin/innkeeper.php":          code + "/plugins/innkeeper/innkeeper.php",
		"plugin/rcube_db_innkeeper.php": code + "/plugins/innkeeper/rcube_db_innkeeper.php",
		"managesieve.inc.php":           code + "/plugins/managesieve/config.inc.php",
		"signon.php":                    code + "/public_html/signon.php",
		"signon.js":                     code + "/program/js/innkeeper-signon.js",
		"ticket.php":                    Dir + "/ticket.php",
	} {
		b, err := files.ReadFile("files/" + src)
		if err != nil {
			return err
		}
		if err := i.Write(dst, b, 0o644, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

// settings is what a project's webmail reads.
type settings struct {
	Dir     string `json:"dir"`
	Tickets string `json:"tickets"`
	// Secret is the key with which sessions keep passwords.
	Secret string            `json:"secret"`
	Boxes  map[string]string `json:"boxes"`
}

// folders makes a project's, and returns its webmail's user.
func (i *Installer) folders(acct string, of uint32) (id int, err error) {
	if err := account.CheckName(acct); err != nil {
		return 0, err
	}
	uid, err := post.WebmailUserID(of)
	if err != nil {
		return 0, err
	}
	id = int(uid)
	own := DataDir + "/" + acct
	for _, d := range []struct {
		path  string
		mode  fs.FileMode
		owner int
	}{
		{DataDir, 0o711, 0},
		{own, 0o711, 0},
		{own + "/boxes", 0o700, id},
		{own + "/sessions", 0o700, id},
		{own + "/tmp", 0o700, id},
		{RunDir, 0o711, 0},
		{RunDir + "/" + acct, 0o700, id},
		{ConfDir, 0o711, 0},
	} {
		full := i.Path(d.path)
		if err := sysfile.MkdirAll(filepath.Dir(full)); err != nil { // root's
			return 0, err
		}
		if err := pinned.MakeDir(full, d.mode, d.owner, d.owner); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (i *Installer) project(p Project) error {
	id, err := i.folders(p.Account, p.UID)
	if err != nil {
		return err
	}
	own, tickets := DataDir+"/"+p.Account, RunDir+"/"+p.Account
	secret, err := i.Secret(own + "/secret")
	if err != nil {
		return err
	}
	boxes := p.Boxes
	if boxes == nil {
		boxes = map[string]string{}
	}
	// Roundcube wants 32 characters for its cipher.
	b, err := json.Marshal(settings{Dir: own, Tickets: tickets, Secret: secret[:32], Boxes: boxes}) //nolint:gosec // for the project's webmail alone
	if err != nil {
		return err
	}
	if err := i.Write(ConfDir+"/"+p.Account+".json", b, 0o640, 0, id); err != nil {
		return err
	}
	return i.forget(own+"/boxes", boxes)
}

// boxFile are a mailbox's: an SQLite file and those that SQLite has beside it.
var boxFile = regexp.MustCompile(`^([0-9a-f-]{36})\.sqlite(-wal|-shm|-journal)?$`)

// forget removes the files of mailboxes that are gone. The folder is the webmail's user's,
// so that nothing in it is followed.
func (i *Installer) forget(dir string, boxes map[string]string) error {
	there := map[string]bool{}
	for _, id := range boxes {
		there[id] = true
	}
	root, err := os.OpenRoot(i.Path(dir))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	list, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range list {
		if m := boxFile.FindStringSubmatch(e.Name()); m != nil && !there[m[1]] {
			errs = append(errs, root.Remove(e.Name()))
		}
	}
	return errors.Join(errs...)
}

// clean removes what projects have that have no webmail any longer.
func (i *Installer) clean(keep map[string]bool) error {
	var errs []error
	for _, d := range []string{DataDir, RunDir, ConfDir} {
		list, err := os.ReadDir(i.Path(d))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range list {
			name := strings.TrimSuffix(e.Name(), ".json")
			if keep[name] || account.CheckName(name) != nil {
				continue
			}
			errs = append(errs, os.RemoveAll(i.Path(d+"/"+e.Name())))
		}
	}
	return errors.Join(errs...)
}
