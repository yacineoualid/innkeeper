// SPDX-License-Identifier: AGPL-3.0-only

package rebuild

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
)

// fetch unpacks a backup of Innkeeper itself into a folder of root's. The
// control plane's user may pass through it, to the database's copy and to
// nothing else.
func (c *Command) fetch(ctx context.Context, src backup.Source, dir string) error {
	uid, gid, err := c.System.Owner()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil { //nolint:gosec // as the packages make it
		return err
	}
	if err := errors.Join(os.Mkdir(dir, 0o700), os.Chmod(dir, 0o710), c.System.Chown(dir, 0, gid)); err != nil { //nolint:gosec // see above
		return err
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := c.Reader.Folder(ctx, src, ownbackup.Inside, pw)
		_ = pw.CloseWithError(err)
		done <- err
	}()
	err = unpack(pr, dir)
	_ = pr.CloseWithError(err)
	if read := <-done; read != nil && !errors.Is(read, io.ErrClosedPipe) {
		err = read
	}
	if err != nil {
		return fmt.Errorf("read the backup of Innkeeper itself: %w", err)
	}
	for _, name := range []string{ownbackup.DatabaseFile, ownbackup.KeyFile, ownbackup.InstallationFile, ownbackup.RepositoriesFile} {
		if fi, err := os.Lstat(filepath.Join(dir, name)); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("the backup of Innkeeper itself lacks %s", name)
		}
	}
	return c.System.Chown(filepath.Join(dir, ownbackup.DatabaseFile), uid, gid)
}

// unpack writes files, folders and links of an archive into a folder, all of
// them for their owner only.
func unpack(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for a := tar.NewReader(r); ; {
		h, err := a.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("it has %q", h.Name)
		}
		if name == "." {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.Mkdir(name, 0o700)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		case tar.TypeReg:
			var f *os.File
			if f, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
				_, err = io.Copy(f, a) //nolint:gosec // it is as large as it was
				err = errors.Join(err, f.Close())
			}
		}
		if err != nil {
			return err
		}
	}
}

// The control plane's settings that a restore looks at.
const (
	envDatabase = "INNKEEPER_DATABASE_URL"
	envKeyFile  = "INNKEEPER_KEY_FILE"
	envURL      = "INNKEEPER_PUBLIC_URL"
	envCert     = "INNKEEPER_TLS_CERT"
	envKey      = "INNKEEPER_TLS_KEY"
	envAgents   = "INNKEEPER_AGENT_ADDRESS"
	envListen   = "INNKEEPER_AGENT_LISTEN"
)

// The files of the settings that a restore puts back. The rest of
// /etc/innkeeper is the agent's, which writes it anew.
const (
	coreEnv = "core.env"
	edgeEnv = "edge.env"
	tlsDir  = "tls"
)

// readEnv reads a file of settings, as systemd does.
func readEnv(name string) (map[string]string, error) {
	b, err := os.ReadFile(name) //nolint:gosec // the caller's
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	out := map[string]string{}
	for l := range strings.Lines(string(b)) {
		if key, value, ok := envLine(l); ok {
			out[key] = value
		}
	}
	return out, err
}

func envLine(l string) (key, value string, ok bool) {
	l = strings.TrimSpace(l)
	key, value, ok = strings.Cut(l, "=")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	if !ok || strings.HasPrefix(l, "#") {
		return "", "", false
	}
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return key, value, true
}

// inBackup is where a file of the settings is in the backup; "" for one that is
// elsewhere.
func inBackup(work, name string) string {
	rel, err := filepath.Rel(settingsDir, name)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return ""
	}
	return filepath.Join(work, ownbackup.SettingsDir, rel)
}

// panelFile finds a file of the panel's certificate: in the backup, or on this
// server.
func (c *Command) panelFile(work, name string) (string, error) {
	if at := inBackup(work, name); at != "" {
		if fi, err := os.Lstat(at); err == nil && fi.Mode().IsRegular() {
			return at, nil
		}
		if to, err := os.Readlink(at); err == nil {
			name = to
			if !filepath.IsAbs(to) {
				name = filepath.Join(settingsDir, filepath.Dir(strings.TrimPrefix(at, filepath.Join(work, ownbackup.SettingsDir))), to)
			}
		}
	}
	if fi, err := os.Stat(c.path(name)); err == nil && fi.Mode().IsRegular() {
		return c.path(name), nil
	}
	return "", fmt.Errorf("the panel's certificate is not whole: %s is neither in the backup nor on this server. "+
		"Put it there first, or give a certificate for the panel with --panel-cert and --panel-key", name)
}

// checkPanel makes sure that the panel can start with the settings of the
// backup.
func (c *Command) checkPanel(work string) error {
	env, err := readEnv(filepath.Join(work, ownbackup.SettingsDir, coreEnv))
	if err != nil {
		return err
	}
	cert, key := c.PanelCert, c.PanelKey
	if cert != "" && !strings.HasPrefix(env[envURL], "https://") {
		return errors.New("the panel had no address of its own: it was opened on the server itself, such as through an SSH tunnel. " +
			"Leave out its certificate; once Innkeeper is back, the installer gives the panel an address, with --public-url, --tls-cert and --tls-key")
	}
	if cert == "" {
		if env[envCert] == "" {
			return nil // it listens on this server only
		}
		if cert, err = c.panelFile(work, env[envCert]); err != nil {
			return err
		}
		if key, err = c.panelFile(work, env[envKey]); err != nil {
			return err
		}
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		return fmt.Errorf("the panel's certificate cannot be used: %w", err)
	}
	return nil
}

// settings puts the settings of Innkeeper's services back.
func (c *Command) settings(work string) error {
	_, gid, err := c.System.Owner()
	if err != nil {
		return err
	}
	from := filepath.Join(work, ownbackup.SettingsDir)
	// What the edge's settings name is its test CA's certificate, which is no
	// secret.
	open := map[string]bool{}
	write := func(name string, body []byte) error {
		if open[name] {
			return sysfile.Write(c.path(name), body, 0o644)
		}
		// The control plane reads them, but nobody else.
		if err := sysfile.Write(c.path(name), body, 0o640); err != nil {
			return err
		}
		return c.System.Chown(c.path(name), 0, gid)
	}
	copyFile := func(at, name string) error {
		fi, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return c.link(at, name)
		}
		if err != nil || !fi.Mode().IsRegular() {
			return err
		}
		body, err := os.ReadFile(at) //nolint:gosec // the command's own folder
		if err != nil {
			return err
		}
		return write(name, body)
	}
	env, err := readEnv(filepath.Join(from, coreEnv))
	if err != nil {
		return err
	}
	edge, err := readEnv(filepath.Join(from, edgeEnv))
	if err != nil {
		return err
	}
	if err := copyFile(filepath.Join(from, edgeEnv), filepath.Join(settingsDir, edgeEnv)); err != nil {
		return err
	}
	// The files of a folder for the panel's certificate, and those that the
	// settings name.
	if err := sysfile.MkdirAll(c.path(settingsDir)); err != nil {
		return err
	}
	var files []string
	if err := filepath.WalkDir(filepath.Join(from, tlsDir), func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, name)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	for _, value := range edge {
		if at := inBackup(work, value); at != "" && !slices.Contains(files, at) {
			files, open[value] = append(files, at), true
		}
	}
	for _, value := range env {
		if at := inBackup(work, value); at != "" && !slices.Contains(files, at) {
			files = append(files, at)
		}
	}
	for _, at := range files {
		rel, err := filepath.Rel(from, at)
		if err != nil {
			return err
		}
		if err := copyFile(at, filepath.Join(settingsDir, rel)); err != nil {
			return err
		}
	}
	if err := c.closeFolder(filepath.Join(settingsDir, tlsDir), gid); err != nil {
		return err
	}
	if c.PanelCert != "" {
		for name, at := range map[string]string{envCert: c.PanelCert, envKey: c.PanelKey} {
			body, err := os.ReadFile(at) //nolint:gosec // the administrator's own argument
			if err != nil {
				return err
			}
			to := env[name]
			if inBackup(work, to) == "" {
				to = filepath.Join(settingsDir, tlsDir, map[string]string{envCert: "panel.crt", envKey: "panel.key"}[name])
			}
			_ = os.Remove(c.path(to)) // it may be a link that led elsewhere
			if err := write(to, body); err != nil {
				return err
			}
			env[name] = to
		}
	}
	body, err := os.ReadFile(filepath.Join(from, coreEnv)) //nolint:gosec // the command's own folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	now, err := readEnv(c.path(c.EnvFile))
	if err != nil {
		return err
	}
	return write(c.EnvFile, c.mergeEnv(body, env, now))
}

// link makes a link again that was in the settings, such as to a certificate
// that another program renews, if it leads somewhere here.
func (c *Command) link(at, name string) error {
	to, err := os.Readlink(at)
	if err != nil {
		return err
	}
	target := to
	if !filepath.IsAbs(to) {
		target = filepath.Join(filepath.Dir(name), to)
	}
	if _, err := os.Stat(c.path(target)); err != nil {
		return nil //nolint:nilerr // it would lead nowhere; checkPanel saw to the certificate
	}
	if err := sysfile.MkdirAll(filepath.Dir(c.path(name))); err != nil {
		return err
	}
	if err := os.Remove(c.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Symlink(to, c.path(name))
}

// closeFolder keeps others than the control plane out of a folder.
func (c *Command) closeFolder(name string, gid int) error {
	if !isDir(c.path(name)) {
		return nil
	}
	return errors.Join(os.Chmod(c.path(name), 0o750), c.System.Chown(c.path(name), 0, gid)) //nolint:gosec // the group is the control plane's
}

// mergeEnv returns the settings of the backup, but for what is this server's: its
// database and key file, and its address if the other servers knew the old one
// by its number.
func (c *Command) mergeEnv(body []byte, env, now map[string]string) []byte {
	set := map[string]string{envDatabase: now[envDatabase], envKeyFile: now[envKeyFile], envCert: env[envCert], envKey: env[envKey], envAgents: c.agentAddress(env[envAgents], now[envAgents])}
	var out bytes.Buffer
	for l := range strings.Lines(string(body)) {
		if key, _, ok := envLine(l); ok {
			if _, mine := set[key]; mine {
				continue
			}
		}
		out.WriteString(strings.TrimRight(l, "\r\n") + "\n")
	}
	for _, key := range []string{envDatabase, envKeyFile, envCert, envKey, envAgents} {
		if set[key] != "" {
			out.WriteString(key + "=" + set[key] + "\n")
		}
	}
	return out.Bytes()
}

// agentAddress is where other servers find this one: as before, unless that is
// the number of a server that this one is not.
func (c *Command) agentAddress(was, now string) string {
	host, port, err := net.SplitHostPort(was)
	if err != nil {
		return cmp.Or(was, now)
	}
	ip, err := netip.ParseAddr(host)
	own := c.System.Addresses()
	if err != nil || slices.Contains(own, ip) {
		return was
	}
	if now != "" {
		return now
	}
	for _, a := range own {
		if a.Is4() == ip.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() {
			return net.JoinHostPort(a.String(), port)
		}
	}
	return was
}

// keyFile puts the key-encryption key back. Another one that is there opens only
// the database that is replaced, whose copy may be of use to somebody. undo puts
// that one back, if there was one.
func (c *Command) keyFile(from string) (undo func() error, err error) {
	undo = func() error { return nil }
	uid, gid, err := c.System.Owner()
	if err != nil {
		return undo, err
	}
	key, err := os.ReadFile(from) //nolint:gosec // the command's own folder
	if err != nil {
		return undo, err
	}
	at := c.path(c.KeyFile)
	switch old, err := os.ReadFile(at); { //nolint:gosec // the control plane's own
	case err == nil && bytes.Equal(old, key):
		return undo, nil
	case err == nil:
		if err := os.Rename(at, at+".before-restore"); err != nil {
			return undo, err
		}
		undo = func() error { return os.Rename(at+".before-restore", at) }
	case !errors.Is(err, fs.ErrNotExist):
		return undo, err
	}
	dir := filepath.Dir(at)
	if !isDir(dir) { // systemd makes it when the control plane first starts
		if err := errors.Join(sysfile.MkdirAll(filepath.Dir(dir)), os.Mkdir(dir, 0o700), c.System.Chown(dir, uid, gid)); err != nil {
			return undo, err
		}
	}
	return undo, errors.Join(sysfile.Write(at, key, 0o600), c.System.Chown(at, uid, gid))
}
