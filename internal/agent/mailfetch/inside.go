// SPDX-License-Identifier: AGPL-3.0-only

package mailfetch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// What stands in this file runs in the sandbox, as the project's mail user and without
// a network: `innkeeperd mail-fetch`. It has one way out, a socket behind which the
// agent has a connection to the old server. It speaks TLS over that, and passes on to
// Dovecot what is in it.

const (
	// InsideImage is where the sandbox has the image, and insideWay the way out.
	InsideImage = "/image"
	insideWay   = "/way"
	wayName     = "out"
	// again is how often Dovecot is asked to go on when it says that something changed
	// meanwhile.
	again = 3
)

// caged is a fetch in the sandbox.
type caged struct {
	task Task
	// image, way and tmp are folders, and dovecot is doveadm.
	image, way, tmp, dovecot string

	mu sync.Mutex
	// trouble is the first thing that went wrong with a connection.
	trouble error
}

// Main is `innkeeperd mail-fetch UID`, with a Task on its input. An error is for people.
func Main(ctx context.Context, args []string, task io.Reader) error {
	in := &caged{image: InsideImage, way: insideWay, tmp: os.TempDir(), dovecot: "/usr/bin/doveadm"}
	if len(args) != 1 {
		return errors.New("nobody says as whom")
	}
	if err := Become(args[0]); err != nil {
		return err
	}
	if err := in.read(task); err != nil {
		return err
	}
	return in.fetch(ctx)
}

// Become makes this program one of a project's mail user. systemd cannot start it as
// that, as the user has no name. Until here, it was root with no other right than this.
func Become(user string) error {
	uid, err := strconv.Atoi(user)
	if err != nil || !post.IsMailUser(uint32(uid)) || strconv.Itoa(uid) != user { //nolint:gosec // looked at after
		return errors.New("this is no user of a project's mail")
	}
	if err := errors.Join(syscall.Setgroups(nil), syscall.Setresgid(uid, uid, uid), syscall.Setresuid(uid, uid, uid)); err != nil {
		return err
	}
	if os.Getuid() != uid || os.Getgid() != uid || syscall.Setuid(0) == nil {
		return errors.New("this program is still root")
	}
	return nil
}

func (in *caged) read(task io.Reader) error {
	if err := json.NewDecoder(io.LimitReader(task, 1<<20)).Decode(&in.task); err != nil {
		return errors.New("what is to be fetched cannot be read")
	}
	return nil
}

func (in *caged) fetch(ctx context.Context) error {
	how, err := in.signIn(ctx)
	if err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	go in.pass(ctx, ln)
	settings := filepath.Join(in.tmp, "dovecot.conf")
	if err := os.WriteFile(settings, []byte(in.settings(ln.Addr().(*net.TCPAddr).Port, how)), 0o600); err != nil {
		return err
	}
	for n := 1; ; n++ {
		err := in.doveadm(ctx, settings, how)
		var exit *exec.ExitError
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &exit) && exit.ExitCode() == 2:
			// Something changed while it was read. What is missing comes the next time.
			if n == again {
				return nil
			}
			continue
		}
		in.mu.Lock()
		defer in.mu.Unlock()
		if in.trouble != nil {
			return in.trouble
		}
		return err
	}
}

// doveadm makes the image, or brings it up to date.
func (in *caged) doveadm(ctx context.Context, settings string, how folders) error {
	args := []string{"-c", settings, "backup", "-R"}
	for _, o := range how.Others {
		args = append(args, "-x", o, "-x", o+"/*")
	}
	cmd := exec.CommandContext(ctx, in.dovecot, append(args, "imapc:")...) //nolint:gosec // no shell; the names of folders are arguments of their own
	cmd.Dir, cmd.Env = in.tmp, []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "USER=mail", "HOME=" + in.tmp}
	said := &dump.Tail{}
	cmd.Stdout, cmd.Stderr = io.Discard, said
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if err == nil {
		return nil
	}
	return &doveadmError{err: err, said: in.clean(said.String())}
}

type doveadmError struct {
	err  error
	said string
}

func (e *doveadmError) Error() string {
	if e.said == "" {
		return "Dovecot could not fetch the mail: " + e.err.Error()
	}
	return "Dovecot could not fetch all of the mail: " + e.said
}

func (e *doveadmError) Unwrap() error { return e.err }

// clean takes the last thing that Dovecot said, without what is only so in here.
func (in *caged) clean(said string) string {
	last := strings.TrimSpace(said)
	if i := strings.LastIndex(last, "Error: "); i >= 0 {
		last = last[i+len("Error: "):]
	}
	for _, secret := range []string{in.task.Password, strconv.Quote(in.task.Password)} {
		if secret != "" {
			last = strings.ReplaceAll(last, secret, "…")
		}
	}
	return short(strings.ReplaceAll(last, "127.0.0.1", in.task.Host))
}

// short makes one short line of what somebody else wrote.
func short(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))), " ")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

// settings are Dovecot's, for this one fetch. Nobody but this user reads the file.
func (in *caged) settings(port int, how folders) string {
	id := strconv.Itoa(os.Getuid())
	prefix := ""
	if how.Prefix != "" {
		prefix = "imapc_list_prefix = " + value(how.Prefix) + "\n"
	}
	return `base_dir = ` + in.tmp + `/run
log_path = /dev/stderr
info_log_path = /dev/null
ssl = no
mail_location = maildir:` + in.image + `/Maildir
mail_home = ` + in.tmp + `
mail_uid = ` + id + `
mail_gid = ` + id + `
first_valid_uid = 1
imapc_host = 127.0.0.1
imapc_port = ` + strconv.Itoa(port) + `
imapc_ssl = no
imapc_user = ` + strings.ReplaceAll(value(in.task.User), "%", "%%") + `
imapc_password = ` + value(in.task.Password) + `
` + prefix + `imapc_features = rfc822.size fetch-headers
mail_prefetch_count = 20
mail_fsync = never
namespace inbox {
  inbox = yes
  separator = /
}
`
}

// value writes a text as one of Dovecot's settings. In some, such as the user name, %
// begins a variable, and stands for itself if it is there twice. In others, such as the
// password, it does not.
func value(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// connect opens a connection to the old server, over the way out, up to where the
// server has said who it is, and it is encrypted.
func (in *caged) connect(ctx context.Context) (net.Conn, error) {
	raw, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(in.way, wayName))
	if err != nil {
		return nil, err
	}
	c, err := in.encrypt(ctx, raw)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return c, nil
}

func (in *caged) encrypt(ctx context.Context, raw net.Conn) (net.Conn, error) {
	if in.task.Port == post.PortSTARTTLS {
		// What the server says before it is encrypted may be from anybody. Nothing of it
		// is used.
		c := newClient(raw)
		if err := c.greet(); err != nil {
			return nil, err
		}
		if _, err := c.do("STARTTLS"); err != nil {
			return nil, fmt.Errorf("%s offers no encryption at port %d: %s", in.task.Host, in.task.Port, short(err.Error()))
		}
		if c.r.Buffered() > 0 {
			return nil, errors.New("the server says something before the connection is encrypted")
		}
	}
	cfg := &tls.Config{ServerName: in.task.Host, MinVersion: tls.VersionTLS12}
	if len(in.task.Roots) > 0 {
		cfg.RootCAs = x509.NewCertPool()
		cfg.RootCAs.AppendCertsFromPEM(in.task.Roots)
	}
	c := tls.Client(raw, cfg)
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	if err := c.HandshakeContext(ctx); err != nil {
		var bad *tls.CertificateVerificationError
		if errors.As(err, &bad) {
			return nil, fmt.Errorf("the certificate of %s does not fit: %w. Use the name that the certificate has", in.task.Host, bad.Err)
		}
		var op *net.OpError
		if errors.Is(err, io.EOF) || errors.As(err, &op) {
			return nil, fmt.Errorf("%s ended the connection before it was encrypted", in.task.Host)
		}
		return nil, fmt.Errorf("%s does not speak TLS as it should: %w", in.task.Host, err)
	}
	return c, nil
}

// signIn tries the password, and asks how the folders are called.
func (in *caged) signIn(ctx context.Context) (folders, error) {
	conn, err := in.connect(ctx)
	if err != nil {
		return folders{}, in.lost(err)
	}
	defer func() { _ = conn.Close() }()
	c := newClient(conn)
	if in.task.Port != post.PortSTARTTLS {
		if err := c.greet(); err != nil {
			return folders{}, in.lost(err)
		}
	}
	if _, err := c.do("LOGIN", in.task.User, in.task.Password); err != nil {
		var no says
		if errors.As(err, &no) {
			return folders{}, fmt.Errorf("%s does not take the user name or the password. It says: %s", in.task.Host, short(string(no)))
		}
		return folders{}, in.lost(err)
	}
	how, err := c.names()
	if err != nil {
		return folders{}, in.lost(err)
	}
	_, _ = c.do("LOGOUT")
	return how, nil
}

// lost puts an error of a connection into words.
func (in *caged) lost(err error) error {
	var no says
	switch {
	case errors.As(err, &no):
		return fmt.Errorf("%s says: %s", in.task.Host, short(string(no)))
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed), errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("%s ends the connection, or does not answer", in.task.Host)
	}
	return errors.New(short(err.Error()))
}

// pass gives Dovecot connections to the old server.
func (in *caged) pass(ctx context.Context, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = c.Close() }()
			out, err := in.connect(ctx)
			if err != nil {
				in.note(in.lost(err))
				return
			}
			defer func() { _ = out.Close() }()
			// The greeting was read with STARTTLS, and Dovecot waits for one.
			if in.task.Port == post.PortSTARTTLS {
				if _, err := io.WriteString(c, "* OK Ready.\r\n"); err != nil {
					return
				}
			}
			join(c, out)
		}()
	}
}

func (in *caged) note(err error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.trouble == nil {
		in.trouble = err
	}
}

// join passes on what comes from each side, until one of them ends.
func join(a, b net.Conn) {
	done := make(chan struct{}, 2)
	for _, p := range [][2]net.Conn{{a, b}, {b, a}} {
		go func() {
			_, _ = io.Copy(p[0], p[1])
			done <- struct{}{}
		}()
	}
	<-done
	_, _ = a.Close(), b.Close()
	<-done
}
