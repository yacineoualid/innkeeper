// SPDX-License-Identifier: AGPL-3.0-only

// Package ftpd is ik-ftp, which speaks FTP with encryption (ADR-0062). It has no rights and
// sees no files: the agent checks each password, starts OpenSSH's sftp-server in the
// project's cage, and hands over its two ends.
package ftpd

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	ftpserver "github.com/fclairamb/ftpserverlib"

	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/inside"
)

const (
	// idle is how long somebody may say nothing, in seconds. Programs send NOOP before.
	idle = 15 * 60
	// dataPatience is how long a program has to open a data connection, in seconds.
	dataPatience = 30
	// maxConnections is how many there are at once, and maxStrangers how many of those
	// that have not signed in may come from one address.
	maxConnections, maxStrangers = 200, 10
)

// Config configures the program.
type Config struct {
	// Dir has the settings and the certificate, and Agent is the agent's socket.
	Dir, Agent string
	// Explicit is the port where TLS begins with AUTH TLS, and Implicit the one where it
	// begins at once; either may be nil.
	Explicit, Implicit net.Listener
	Log                *slog.Logger

	// Tests have other ports for data, and less patience.
	firstPort, lastPort int
	patience            time.Duration
}

// Run serves until ctx ends.
func Run(ctx context.Context, c Config) error {
	if c.firstPort == 0 {
		c.firstPort, c.lastPort = ftp.FirstDataPort, ftp.LastDataPort
	}
	if c.patience == 0 {
		c.patience = ftp.PatienceToSignIn
	}
	if c.Explicit == nil && c.Implicit == nil {
		return errors.New("there is nothing to listen at")
	}
	settings, err := readSettings(filepath.Join(c.Dir, ftp.SettingsFile))
	if err != nil {
		return err
	}
	certs := newCertificates(c.Dir)
	if _, err := certs.get(nil); err != nil {
		return err
	}
	door := newDoor(maxConnections, maxStrangers)
	errs := make(chan error, 2)
	var servers []*ftpserver.FtpServer
	serve := func(ln net.Listener, implicit bool, first, last int) error {
		d := &driver{c: c, settings: settings, certs: certs, door: door, implicit: implicit, first: first, last: last}
		d.listener = door.guard(ln)
		if implicit {
			d.listener = tls.NewListener(d.listener, certs.config)
		}
		s := ftpserver.NewFtpServer(d)
		// It says each command, and what strangers send in it.
		s.Logger = slog.New(slog.DiscardHandler)
		if err := s.Listen(); err != nil {
			return err
		}
		servers = append(servers, s)
		go func() { errs <- s.Serve() }()
		return nil
	}
	// Each has ports of its own for data, as two servers do not share them.
	split := c.lastPort - (c.lastPort-c.firstPort+1)/10
	if c.Explicit != nil {
		err = serve(c.Explicit, false, c.firstPort, split)
	}
	if err == nil && c.Implicit != nil {
		err = serve(c.Implicit, true, split+1, c.lastPort)
	}
	if err == nil {
		c.Log.Info("ready", "name", settings.Host)
		select {
		case <-ctx.Done():
		case err = <-errs:
		}
	}
	for _, s := range servers {
		_ = s.Stop()
	}
	door.close()
	return err
}

// driver is what the library asks. There is one for each port.
type driver struct {
	c           Config
	settings    ftp.Settings
	certs       *certificates
	door        *door
	listener    net.Listener
	implicit    bool
	first, last int
}

func (d *driver) GetSettings() (*ftpserver.Settings, error) {
	s := &ftpserver.Settings{
		Listener:                        d.listener,
		Banner:                          "FTP",
		TLSRequired:                     ftpserver.MandatoryEncryption,
		PassiveTransferPortRange:        ftpserver.PortRange{Start: d.first, End: d.last},
		PassiveTransferPortMultiplexing: true,
		PasvConnectionsCheck:            ftpserver.IPMatchRequired,
		PublicIPResolver:                d.publicIP,
		// In active mode, the server connects to wherever it is told.
		DisableActiveMode: true,
		IdleTimeout:       idle, ConnectionTimeout: dataPatience,
		// Files are taken as they are.
		DefaultTransferType: ftpserver.TransferTypeBinary, DisableASCIIConversion: true,
		// It would say how many others there are.
		DisableSTAT: true,
	}
	if d.implicit {
		s.TLSRequired = ftpserver.ImplicitEncryption
	}
	return s, nil
}

// publicIP is the address for data connections, for programs that ask with PASV. Behind
// a hoster's NAT, the server's own is not the one that others know.
func (d *driver) publicIP(cc ftpserver.ClientContext) (string, error) {
	local, remote := addressOf(cc.LocalAddr()), addressOf(cc.RemoteAddr())
	if d.settings.IPv4 != "" && !inside.Outside(local) && inside.Outside(remote) {
		return d.settings.IPv4, nil
	}
	if !local.Is4() {
		return "", errors.New("this is not IPv4: use EPSV")
	}
	return local.String(), nil
}

func (d *driver) GetTLSConfig() (*tls.Config, error) { return d.certs.config, nil }

func (d *driver) ClientConnected(cc ftpserver.ClientContext) (string, error) {
	// Whoever does not sign in soon takes a place from others.
	who := &visitor{}
	cc.SetExtra(who)
	who.timer = time.AfterFunc(d.c.patience, func() {
		if who.session() == nil {
			_ = cc.Close()
		}
	})
	return "FTP, with encryption only", nil
}

func (d *driver) ClientDisconnected(cc ftpserver.ClientContext) {
	if who, ok := cc.Extra().(*visitor); ok {
		who.timer.Stop()
		who.leave()
	}
}

// visitor is somebody who is connected.
type visitor struct {
	timer *time.Timer
	mu    sync.Mutex
	s     *session
	gone  bool
}

func (v *visitor) session() *session {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.s
}

// enter gives a visitor their session, and reports whether they are still there.
func (v *visitor) enter(s *session) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.gone || v.s != nil {
		return false
	}
	v.s = s
	return true
}

func (v *visitor) leave() {
	v.mu.Lock()
	s := v.s
	v.gone = true
	v.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// problem is an error that whoever signs in may read.
type problem string

func (p problem) Error() string { return string(p) }

func (d *driver) AuthUser(cc ftpserver.ClientContext, user, pass string) (ftpserver.ClientDriver, error) {
	from := addressOf(cc.RemoteAddr())
	who, ok := cc.Extra().(*visitor)
	if !ok || who.session() != nil {
		return nil, problem("sign in with a connection of its own")
	}
	log := d.c.Log.With("address", from.String())
	if ftp.CheckLogin(user) != nil {
		// Not written down: it may be a password that somebody typed in the wrong field.
		user = ""
	}
	s, err := signIn(d.c.Agent, ftp.Task{Login: user, Password: pass, Address: from.String()}, log.With("login", user))
	if err != nil {
		var p problem
		if errors.As(err, &p) {
			log.Info("a sign-in failed", "login", user, "problem", p.Error())
			return nil, p
		}
		log.Error("a sign-in did not work", "login", user, "error", err)
		return nil, problem("it does not work right now: try again in a minute")
	}
	if !who.enter(s) {
		s.close()
		return nil, problem("sign in again")
	}
	d.door.signedIn(cc.RemoteAddr())
	log.Info("signed in", "login", user, "folder", s.files.base)
	go s.follow(func() { _ = cc.Close() })
	return s.files, nil
}

func addressOf(a net.Addr) netip.Addr {
	p, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return netip.Addr{}
	}
	return p.Addr().Unmap().WithZone("")
}

// certificates has the server's certificate, and the next one as soon as the agent wrote
// it down.
type certificates struct {
	dir string
	// config is the same one for all connections, so that data connections can resume the
	// session of the sign-in.
	config *tls.Config

	mu   sync.Mutex
	of   time.Time
	cert *tls.Certificate
}

func newCertificates(dir string) *certificates {
	c := &certificates{dir: dir}
	c.config = &tls.Config{ //nolint:gosec // for the version, see below
		MinVersion: tls.VersionTLS12,
		// Not 1.3: there, the server sends tickets after the handshake. A program that
		// uploads does not read them, and when it closes the connection, the kernel throws
		// away what was not read here yet. curl, PHP and WinSCP all lost the ends of files
		// that way. With 1.2, tickets are a part of the handshake.
		MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		GetCertificate: c.get,
	}
	return c
}

func (c *certificates) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	certFile := filepath.Join(c.dir, ftp.CertFile)
	fi, err := os.Stat(certFile)
	if err == nil && (c.cert == nil || !fi.ModTime().Equal(c.of)) {
		var next tls.Certificate
		if next, err = tls.LoadX509KeyPair(certFile, filepath.Join(c.dir, ftp.KeyFile)); err == nil {
			c.cert, c.of = &next, fi.ModTime()
		}
	}
	if c.cert != nil {
		return c.cert, nil // perhaps the old one, while the agent writes the next
	}
	return nil, fmt.Errorf("read the certificate: %w", err)
}
