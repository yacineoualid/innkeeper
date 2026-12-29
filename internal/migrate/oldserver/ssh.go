// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Server is where an old server is, and who it is.
type Server struct {
	// Host is a name or an address.
	Host string
	Port uint16
	// Key is its host key, as authorized_keys has keys, which somebody compared.
	Key string
}

// Errors that say what is wrong with the way to an old server.
var (
	// ErrAway means that nothing answers there, or nothing that speaks SSH.
	ErrAway = errors.New("the old server does not answer")
	// ErrOther means that a server answers that has another key than the one that
	// was compared.
	ErrOther = errors.New("the server that answers has another key than the one that was compared")
	// ErrNotLetIn means that the key of ours is not in its place there.
	ErrNotLetIn = errors.New("the old server does not let us in")
	// ErrNoPanel means that no panel is there that Innkeeper knows.
	ErrNoPanel = errors.New("there is no cPanel on the old server")
)

const (
	knockTimeout = 15 * time.Second
	// aliveEvery is the time between questions whether the other side is there.
	aliveEvery = 30 * time.Second
	// endTimeout is for how long a command may take to end that was told to.
	endTimeout = 10 * time.Second
	maxNoise   = 64 << 10
	maxSaid    = 4 << 10
	user       = "root"
)

// keyKinds are the kinds of host keys, the best first. Each server of cPanel that is
// not much too old has one.
var keyKinds = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}

// NewKey makes a key, and returns it as it is kept in a file, with the public part as
// authorized_keys has it.
func NewKey(comment string) (private []byte, public string, err error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(key, comment)
	if err != nil {
		return nil, "", err
	}
	p, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", err
	}
	return pem.EncodeToMemory(block), Text(p), nil
}

// Public is the public part of a key that NewKey made, as authorized_keys has it.
func Public(private []byte) (string, error) {
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return "", errors.New("the key for the old server cannot be read")
	}
	return Text(signer.PublicKey()), nil
}

// Text is a key as authorized_keys has it, without a comment.
func Text(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// Check checks where a server is said to be.
func (s Server) Check() error {
	if s.Port == 0 {
		return errors.New("the port is not valid")
	}
	if a, err := netip.ParseAddr(s.Host); err == nil {
		if a.Zone() != "" || !usable(a) {
			return errors.New("this address is no other server's")
		}
		return nil
	}
	if len(s.Host) == 0 || len(s.Host) > 253 {
		return errors.New("the name of the old server is not valid")
	}
	for label := range strings.SplitSeq(s.Host, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" || label[0] == '-' {
			return errors.New("the name of the old server is not valid")
		}
	}
	return nil
}

// usable reports whether an address can be another server's. It may be a private one:
// both servers may be in one data centre.
func usable(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() && !a.IsLinkLocalUnicast()
}

// Beside returns the address at which an account's sites answer: its own, as the old server
// says it, or the one at which we reach that server. A server behind another address knows
// only its private one.
func Beside(own string, server netip.Addr) netip.Addr {
	a, err := netip.ParseAddr(own)
	if err != nil || !usable(a) || a.IsPrivate() && !server.IsPrivate() {
		return server
	}
	return a.Unmap()
}

// Reacher reaches old servers.
type Reacher struct {
	// Dial connects; nil means the system's own way. Resolve looks addresses up.
	Dial    func(ctx context.Context, network, address string) (net.Conn, error)
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Log is told of each command that runs there; nil for nobody.
	Log *slog.Logger
	// Came is told of what comes over a connection, and may take its time; nil for nobody.
	Came func(bytes int)
}

// paced tells of what comes.
type paced struct {
	net.Conn
	came func(int)
}

func (p paced) Read(b []byte) (int, error) {
	n, err := p.Conn.Read(b)
	p.came(n)
	return n, err
}

// connect connects. An address of the older kind goes first, always: the line with our
// key over there names the address that we come from.
func (r Reacher) connect(ctx context.Context, s Server) (net.Conn, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	resolve := r.Resolve
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := []netip.Addr(nil), error(nil)
	if a, perr := netip.ParseAddr(s.Host); perr == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = resolve(ctx, s.Host); err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("%w: nobody knows the name %s", ErrAway, s.Host)
	}
	dial := r.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: knockTimeout / 3, KeepAlive: aliveEvery}).DialContext
	}
	var last error
	for _, four := range []bool{true, false} {
		for _, a := range addrs {
			a = a.Unmap()
			if a.Is4() != four {
				continue
			}
			if !usable(a) {
				last = errors.New("this name is no other server's")
				continue
			}
			c, err := dial(ctx, "tcp", net.JoinHostPort(a.String(), strconv.Itoa(int(s.Port))))
			if err == nil {
				return c, nil
			}
			last = err
		}
	}
	return nil, fmt.Errorf("%w on port %d: %w", ErrAway, s.Port, last)
}

// Met is what a server says of itself before anybody is let in.
type Met struct {
	// Key is its host key, as authorized_keys has keys, and Software what answers.
	Key, Software string
	// From is our own address on the way there.
	From netip.Addr
}

var errSeen = errors.New("seen")

// Meet connects to a server, and asks who it is. Nothing of ours goes there.
func (r Reacher) Meet(ctx context.Context, s Server) (Met, error) {
	ctx, cancel := context.WithTimeout(ctx, knockTimeout)
	defer cancel()
	c, err := r.connect(ctx, s)
	if err != nil {
		return Met{}, err
	}
	defer func() { _ = c.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	met := Met{}
	if a, ok := c.LocalAddr().(*net.TCPAddr); ok {
		met.From = a.AddrPort().Addr().Unmap()
	}
	said := &firstLine{Conn: c}
	_, _, _, err = ssh.NewClientConn(said, s.Host, &ssh.ClientConfig{
		User: user, HostKeyAlgorithms: keyKinds, ClientVersion: clientVersion,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			met.Key = Text(k)
			return errSeen
		},
	})
	if met.Key == "" {
		return Met{}, fmt.Errorf("%w with SSH there: %w", ErrAway, cmp.Or(err, io.ErrUnexpectedEOF))
	}
	met.Software = said.line()
	return met, nil
}

const clientVersion = "SSH-2.0-Innkeeper"

// firstLine keeps the beginning of what the other side says.
type firstLine struct {
	net.Conn
	b []byte
}

func (f *firstLine) Read(p []byte) (int, error) {
	n, err := f.Conn.Read(p)
	if room := 255 - len(f.b); room > 0 {
		f.b = append(f.b, p[:min(n, room)]...)
	}
	return n, err
}

// line is the software that the other side says it is, such as OpenSSH_8.7.
func (f *firstLine) line() string {
	for l := range bytes.SplitSeq(f.b, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(l, []byte("SSH-2.0-")); ok {
			return printable(string(rest), 100)
		}
	}
	return ""
}

// Runner runs commands on an old server.
type Runner interface {
	// Run runs a command, and copies what it writes to out. It fails if the command
	// does.
	Run(ctx context.Context, c Command, in io.Reader, out io.Writer) error
}

// Command is a program with its arguments. No shell reads them.
type Command struct {
	Argv []string
	// Quiet leaves it out of the log.
	Quiet bool
	// Plain runs it with the usual priority, as what it starts would keep a lower one.
	Plain bool
	// Err gets what it writes about errors, if that is set.
	Err io.Writer
}

// Conn is a connection to an old server, as root.
type Conn struct {
	client *ssh.Client
	log    *slog.Logger
	host   string
	done   chan struct{}
	once   sync.Once
}

// Connect connects as root, with a private key as NewKey made it, if the server is the
// one that was compared.
func (r Reacher) Connect(ctx context.Context, s Server, private []byte) (*Conn, error) {
	want, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(s.Key))
	if err != nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("the old server's key is not valid")
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return nil, fmt.Errorf("the key for the old server cannot be read: %w", err)
	}
	kinds := []string{want.Type()}
	if want.Type() == ssh.KeyAlgoRSA {
		kinds = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	knock, cancel := context.WithTimeout(ctx, knockTimeout)
	defer cancel()
	c, err := r.connect(knock, s)
	if err != nil {
		return nil, err
	}
	if r.Came != nil {
		c = paced{c, r.Came}
	}
	stop := context.AfterFunc(knock, func() { _ = c.Close() })
	other, same := false, false
	sc, chans, reqs, err := ssh.NewClientConn(c, s.Host, &ssh.ClientConfig{
		User: user, HostKeyAlgorithms: kinds, ClientVersion: clientVersion,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if !bytes.Equal(k.Marshal(), want.Marshal()) {
				other = true
				return ErrOther
			}
			same = true
			return nil
		},
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
	})
	if !stop() && err == nil {
		err = knock.Err()
		_ = sc.Close()
	}
	if err != nil {
		_ = c.Close()
		var no *ssh.AlgorithmNegotiationError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case other || errors.As(err, &no) && no.What == "host key":
			return nil, ErrOther
		case same && knock.Err() == nil:
			return nil, ErrNotLetIn
		}
		return nil, fmt.Errorf("%w with SSH: %w", ErrAway, err)
	}
	conn := &Conn{client: ssh.NewClient(sc, chans, reqs), log: r.Log, host: s.Host, done: make(chan struct{})}
	go conn.alive()
	return conn, nil
}

// Address is where the old server was reached.
func (c *Conn) Address() netip.Addr {
	a, _ := netip.ParseAddrPort(c.client.RemoteAddr().String())
	return a.Addr().Unmap()
}

// alive ends a connection whose other side is gone.
func (c *Conn) alive() {
	t := time.NewTicker(aliveEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
		}
		answered := make(chan error, 1)
		go func() {
			_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
			answered <- err
		}()
		select {
		case err := <-answered:
			if err == nil {
				continue
			}
		case <-c.done:
			return
		case <-time.After(3 * aliveEvery):
		}
		_ = c.client.Close()
		return
	}
}

// Close ends the connection, with all that runs over it.
func (c *Conn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.client.Close()
}

// quoted is an argument as a shell takes it for one word.
func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// line is what the other side's shell gets. Whatever root's own settings there print is
// before the mark. All else runs with the lowest priority: the server has others to serve.
func (c Command) line(mark string) string {
	words := make([]string, len(c.Argv))
	for i, a := range c.Argv {
		words[i] = quoted(a)
	}
	low := "nice -n 19 ionice -c 3 "
	if c.Plain {
		low = ""
	}
	return "exec /bin/sh -c " + quoted("printf '%s\\n' "+mark+"; exec "+low+strings.Join(words, " "))
}

// FailedError is a command that ended with an error.
type FailedError struct {
	Program string
	// Status is -1 if it was ended.
	Status int
	// Said is the last line of what it wrote about it.
	Said string
}

func (f *FailedError) Error() string {
	s := fmt.Sprintf("%s failed on the old server (%d)", f.Program, f.Status)
	if f.Said != "" {
		s += ": " + f.Said
	}
	return s
}

// Run implements Runner.
func (c *Conn) Run(ctx context.Context, cmd Command, in io.Reader, out io.Writer) error {
	if len(cmd.Argv) == 0 {
		return errors.New("no command")
	}
	began := time.Now()
	err := c.run(ctx, cmd, in, out)
	if c.log != nil && !cmd.Quiet {
		c.log.Info("ran a command on an old server", "server", c.host, "command", strings.Join(cmd.Argv, " "), "took", time.Since(began).Round(time.Millisecond), "error", err)
	}
	return err
}

func (c *Conn) run(ctx context.Context, cmd Command, in io.Reader, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("the connection to the old server broke off: %w", err)
	}
	defer func() { _ = s.Close() }()
	if out == nil {
		out = io.Discard
	}
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()
	said := &limited{left: maxSaid}
	s.Stderr = said
	if cmd.Err != nil {
		s.Stderr = io.MultiWriter(said, cmd.Err)
	}
	from, err := s.StdoutPipe()
	if err != nil {
		return err
	}
	if in != nil {
		to, err := s.StdinPipe()
		if err != nil {
			return err
		}
		// Nobody waits for this one: it ends with the session, or with what it reads.
		go func() {
			_, _ = io.Copy(to, in)
			_ = to.Close()
		}()
	}
	var random [12]byte
	_, _ = rand.Read(random[:])
	mark := "innkeeper-" + hex.EncodeToString(random[:])
	if err := s.Start(cmd.line(mark)); err != nil {
		return fmt.Errorf("the old server runs no command: %w", err)
	}
	copied := func() error {
		r := bufio.NewReaderSize(from, 256<<10)
		if err := skipTo(r, mark); err != nil {
			return err
		}
		_, err := r.WriteTo(out)
		return err
	}()
	if copied != nil {
		_ = s.Close() // or the program over there writes on for nobody
	}
	// One that was told to end, and does not say that it did, takes the connection along.
	patience := time.AfterFunc(endTimeout, func() { _ = c.client.Close() })
	defer patience.Stop()
	err = s.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *ssh.ExitError
	switch {
	case errors.As(err, &exit):
		return &FailedError{Program: cmd.Argv[0], Status: exit.ExitStatus(), Said: printable(lastLine(said.b.String()), 500)}
	case copied != nil:
		return copied
	case err != nil:
		return fmt.Errorf("the connection to the old server broke off: %w", err)
	}
	return nil
}

var errNoise = errors.New("the old server does not begin the command")

// skipTo reads until after the line with the mark.
func skipTo(r *bufio.Reader, mark string) error {
	for n := 0; n < maxNoise; {
		l, err := r.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return errNoise
		}
		if bytes.HasSuffix(bytes.TrimRight(l, "\r\n"), []byte(mark)) {
			return nil
		}
		n += len(l)
	}
	return errNoise
}

// limited keeps the beginning of what is written.
type limited struct {
	b    bytes.Buffer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.left -= n
	l.b.Write(p[:n])
	return len(p), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// printable is a text of the other side's for people, without what a terminal or a page
// would do something with.
func printable(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 || r >= '\u200b' && r <= '\u200f' || r >= '\u2028' && r <= '\u202e' || r == '\ufeff' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "")
	}
	return strings.TrimSpace(s)
}

// Trouble is what is wrong, for a page that says what to do.
type Trouble string

// Troubles.
const (
	TroubleAway     Trouble = "away"
	TroubleOther    Trouble = "other"
	TroubleNotLetIn Trouble = "not let in"
	TroubleNoPanel  Trouble = "no panel"
	TroubleElse     Trouble = "else"
)

// TroubleOf returns which one an error is.
func TroubleOf(err error) Trouble {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrOther):
		return TroubleOther
	case errors.Is(err, ErrNotLetIn):
		return TroubleNotLetIn
	case errors.Is(err, ErrAway):
		return TroubleAway
	case errors.Is(err, ErrNoPanel):
		return TroubleNoPanel
	}
	return TroubleElse
}
