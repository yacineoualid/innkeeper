// SPDX-License-Identifier: AGPL-3.0-only

// Package mailer sends the installation's own emails through an SMTP relay
// (ADR-0028, decision 10): always encrypted, to a relay whose certificate is
// valid for its name.
package mailer

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/yacineoualid/innkeeper/internal/inside"
)

const (
	// DefaultPort is the relay's port when none is given.
	DefaultPort = 587
	// dialTimeout bounds the connection, and sendTimeout all of an email.
	dialTimeout = 10 * time.Second
	sendTimeout = time.Minute
)

// Relay is an SMTP server that passes emails on.
type Relay struct {
	Host string
	Port int
	// Sender is the address that emails are from.
	Sender string
	// User is empty for a relay that asks for none.
	User, Password string
	// Name is what this server calls itself to the relay.
	Name string
	// Roots are the certificate authorities to trust; nil means the system's.
	Roots *x509.CertPool
	// Control looks at each address before it is connected to, as a net.Dialer's ControlContext does;
	// nil allows all.
	Control func(ctx context.Context, network, address string, c syscall.RawConn) error
}

// Email is an email to one address: plain text, and files with it if there are some. With a look, it
// has a second form, which says the same.
type Email struct {
	To, Subject, Text string
	At                time.Time
	// From is the name that people see as the sender; empty for "Innkeeper". The address is
	// the relay's.
	From string
	// ReplyTo is where answers go; empty for the sender.
	ReplyTo string
	// Thread is a name that all emails about one thing share: mail programs show them
	// together, and repeat it in an answer. Empty for one that stands alone.
	Thread string
	// Person says that somebody has written it by hand.
	Person bool
	Files  []File
	// Language is that of the text, such as "de"; empty if it is not known.
	Language string
	// Button is what the email asks for, if it asks for one thing.
	Button Button
	// Foot is what the text ends with and nobody has to read, such as why somebody gets it.
	Foot string
	// Look is how it looks besides the plain text; nil for plain text alone.
	Look *Look
}

// File is one that comes with an email.
type File struct {
	Name, Type string
	Data       []byte
}

// Error is why an email could not be sent, for people.
type Error struct {
	// Reason is a sentence.
	Reason string
	// Final says that trying again soon does not help.
	Final bool
	// Address says that the relay refused this one address only.
	Address string
}

func (e *Error) Error() string { return e.Reason }

// startsWithTLS reports whether TLS begins at once on a port: 465, and those
// that relays offer besides, such as 2465.
func startsWithTLS(port int) bool { return port%1000 == 465 }

// Send sends an email. Its error is an *Error, or that of ctx.
func (r Relay) Send(ctx context.Context, m Email) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	body, err := r.write(m)
	if err != nil {
		return &Error{Reason: "The email could not be written: " + err.Error() + ".", Final: true}
	}
	conn, err := (&net.Dialer{Timeout: dialTimeout, ControlContext: r.Control}).DialContext(ctx, "tcp", net.JoinHostPort(r.Host, strconv.Itoa(r.Port)))
	if err != nil {
		return r.dialError(err)
	}
	defer func() { _ = conn.Close() }()
	// A relay that says nothing ends with ctx.
	raw := conn
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	conf := &tls.Config{ServerName: r.Host, MinVersion: tls.VersionTLS12, RootCAs: r.Roots}
	if startsWithTLS(r.Port) {
		secure := tls.Client(conn, conf)
		if err := secure.HandshakeContext(ctx); err != nil {
			return r.tlsError(err)
		}
		conn = secure
	}
	c, err := smtp.NewClient(conn, r.Host)
	if err != nil {
		return r.failed("did not greet this server", err, "If it expects TLS from the start, use port 465.")
	}
	// A server without a host name says what net/smtp says by itself.
	if err := c.Hello(cmp.Or(r.Name, "localhost")); err != nil {
		return r.failed("does not want to talk to this server", err, "")
	}
	if !startsWithTLS(r.Port) {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &Error{Reason: fmt.Sprintf("%s does not offer encryption on port %d, so nothing was sent to it. Try port 465 or 587.", r.Host, r.Port), Final: true}
		}
		if err := c.StartTLS(conf); err != nil {
			return r.tlsError(err)
		}
	}
	if r.User != "" {
		if err := r.signIn(c); err != nil {
			return err
		}
	}
	if err := c.Mail(r.Sender); err != nil {
		return r.failed("does not take emails from "+r.Sender, err, "")
	}
	if err := c.Rcpt(m.To); err != nil {
		e := r.failed("refused the address "+m.To, err, "")
		if e.Final {
			e.Address = m.To
		}
		return e
	}
	w, err := c.Data()
	if err == nil {
		_, err = w.Write(body)
		err = errors.Join(err, w.Close())
	}
	if err != nil {
		return r.failed("did not take the email", err, "")
	}
	_ = c.Quit() // it has the email
	return nil
}

// signIn proves who we are, in whichever way the relay knows. The connection is
// encrypted by now.
func (r Relay) signIn(c *smtp.Client) error {
	_, offered := c.Extension("AUTH")
	ways := strings.Fields(strings.ToUpper(offered))
	var auth smtp.Auth
	switch {
	case slices.Contains(ways, "PLAIN"):
		auth = smtp.PlainAuth("", r.User, r.Password, r.Host)
	case slices.Contains(ways, "LOGIN"):
		auth = &loginAuth{r.User, r.Password}
	case len(ways) == 0:
		return &Error{Reason: r.Host + " does not ask for a user name and a password. Leave both empty.", Final: true}
	default:
		return &Error{Reason: fmt.Sprintf("%s offers no way to sign in with a password (it offers %s).", r.Host, strings.Join(ways, ", ")), Final: true}
	}
	if err := c.Auth(auth); err != nil {
		return r.failed("refused the user name or the password", err, "")
	}
	return nil
}

// loginAuth is the LOGIN mechanism, which some relays offer alone.
type loginAuth struct{ user, password string }

func (a *loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("the connection is not encrypted")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch q := strings.ToLower(string(from)); {
	case strings.HasPrefix(q, "user"):
		return []byte(a.user), nil
	case strings.HasPrefix(q, "pass"):
		return []byte(a.password), nil
	}
	return nil, fmt.Errorf("it asked %q", clip(string(from)))
}

// failed is an error at a step of the conversation. The relay's own words are
// in it, as they often say what to do.
func (r Relay) failed(what string, err error, advice string) *Error {
	e := &Error{Reason: r.Host + " " + what}
	var reply *textproto.Error
	var timeout net.Error
	switch {
	case errors.As(err, &reply):
		e.Final = reply.Code >= 500
		e.Reason += fmt.Sprintf(": %d %s", reply.Code, clip(reply.Msg))
	case errors.As(err, &timeout) && timeout.Timeout():
		e.Reason += " in time"
	case errors.Is(err, io.EOF):
		e.Reason += ": it closed the connection"
	default:
		e.Reason += ": " + cause(err)
	}
	if e.Reason[len(e.Reason)-1] != '.' {
		e.Reason += "."
	}
	if advice != "" && reply == nil {
		e.Reason += " " + advice
	}
	return e
}

func (r Relay) dialError(err error) *Error {
	at := net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	var dns *net.DNSError
	var timeout net.Error
	switch {
	case errors.Is(err, inside.ErrHere), errors.Is(err, inside.ErrInside), errors.Is(err, inside.ErrNever):
		return &Error{Reason: fmt.Sprintf("%s is not on the internet: enter a relay that anybody can reach.", r.Host), Final: true}
	case errors.As(err, &dns):
		return &Error{Reason: fmt.Sprintf("The name %s could not be looked up. Check how it is written.", r.Host)}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &Error{Reason: fmt.Sprintf("Nothing listens at %s.", at)}
	case errors.As(err, &timeout) && timeout.Timeout():
		return &Error{Reason: fmt.Sprintf("%s did not answer. A firewall may be in the way: many server providers block some of the ports for email. Try 465, 587 or another one that the relay offers.", at)}
	}
	return &Error{Reason: fmt.Sprintf("%s could not be reached: %s.", at, cause(err))}
}

func (r Relay) tlsError(err error) *Error {
	var (
		name    x509.HostnameError
		issuer  x509.UnknownAuthorityError
		invalid x509.CertificateInvalidError
		plain   tls.RecordHeaderError
		timeout net.Error
	)
	switch {
	case errors.As(err, &name):
		return &Error{Reason: fmt.Sprintf("The certificate of %s is for another name (%s). Use the name that the provider gives for the relay.", r.Host, clip(strings.Join(name.Certificate.DNSNames, ", ")))}
	case errors.As(err, &issuer):
		return &Error{Reason: fmt.Sprintf("The certificate of %s is from an authority that this server does not trust.", r.Host)}
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return &Error{Reason: fmt.Sprintf("The certificate of %s has expired, or this server's clock is wrong.", r.Host)}
	case errors.As(err, &plain):
		return &Error{Reason: fmt.Sprintf("%s does not begin with TLS on port %d. Try port 587.", r.Host, r.Port), Final: true}
	case errors.As(err, &timeout) && timeout.Timeout():
		return &Error{Reason: fmt.Sprintf("%s did not encrypt the connection in time.", r.Host)}
	}
	return &Error{Reason: fmt.Sprintf("The connection to %s could not be encrypted: %s.", r.Host, cause(err))}
}

// cause is an error in short: of one of the network, such as "connection reset by
// peer", without the addresses and calls in it, which say nothing to people.
func cause(err error) string {
	var op *net.OpError
	var no syscall.Errno
	switch {
	case errors.As(err, &no):
		return no.Error()
	case errors.As(err, &op):
		return clip(op.Err.Error())
	}
	return clip(err.Error())
}

// clip makes foreign text fit into a message: one line, not too long.
func clip(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return strings.TrimRight(s, ".")
}

// write makes the email as it travels.
func (r Relay) write(m Email) ([]byte, error) {
	from, err := mail.ParseAddress(r.Sender)
	if err != nil {
		return nil, fmt.Errorf("the sender's address: %w", err)
	}
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return nil, fmt.Errorf("the address %q: %w", m.To, err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails (crypto/rand)
	_, domain, _ := strings.Cut(from.Address, "@")
	reply := ""
	if m.ReplyTo != "" {
		a, err := mail.ParseAddress(m.ReplyTo)
		if err != nil {
			return nil, fmt.Errorf("the address for answers: %w", err)
		}
		reply = (&mail.Address{Address: a.Address}).String()
	}
	// Words that come from people stay on their line.
	name := strings.Join(strings.Fields(cmp.Or(m.From, "Innkeeper")), " ")
	own, thread := hex.EncodeToString(id), ""
	if m.Thread != "" {
		// In both, as some relays give each email another ID.
		own, thread = own+"."+m.Thread, "<"+m.Thread+"@"+domain+">"
	}
	// Out-of-office answers and the like are not for those that no person writes (RFC 3834).
	auto := "auto-generated"
	if m.Person {
		auto = ""
	}
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", (&mail.Address{Name: name, Address: from.Address}).String()},
		{"Reply-To", reply},
		{"To", (&mail.Address{Address: to.Address}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", m.At.Format(time.RFC1123Z)},
		{"Message-ID", "<" + own + "@" + domain + ">"},
		{"References", thread},
		{"Auto-Submitted", auto},
		{"MIME-Version", "1.0"},
	} {
		if h[1] != "" {
			b.WriteString(h[0] + ": " + h[1] + "\r\n")
		}
	}
	kind, words, err := m.words()
	if err != nil {
		return nil, err
	}
	if len(m.Files) == 0 {
		for _, name := range []string{"Content-Type", "Content-Transfer-Encoding"} {
			if v := kind.Get(name); v != "" {
				b.WriteString(name + ": " + v + "\r\n")
			}
		}
		b.WriteString("\r\n")
		b.Write(words)
		return b.Bytes(), nil
	}
	parts := multipart.NewWriter(&b)
	b.WriteString("Content-Type: multipart/mixed; boundary=" + parts.Boundary() + "\r\n\r\n")
	w, err := parts.CreatePart(kind)
	if err == nil {
		_, err = w.Write(words)
	}
	for _, f := range m.Files {
		if err != nil {
			return nil, err
		}
		w, err = parts.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {f.Type},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": f.Name})},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err == nil {
			err = writeFile(w, f.Data)
		}
	}
	err = errors.Join(err, parts.Close())
	return b.Bytes(), err
}

// words are what an email says: as plain text, or in both forms, the better one last (RFC 2046).
func (m Email) words() (textproto.MIMEHeader, []byte, error) {
	as := func(kind string) textproto.MIMEHeader {
		return textproto.MIMEHeader{"Content-Type": {kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}
	}
	var b bytes.Buffer
	if m.Look == nil {
		err := writeText(&b, m.Text)
		return as("text/plain"), b.Bytes(), err
	}
	parts := multipart.NewWriter(&b)
	for _, p := range [][2]string{{"text/plain", m.Text}, {"text/html", m.Look.page(m)}} {
		w, err := parts.CreatePart(as(p[0]))
		if err == nil {
			err = writeText(w, p[1])
		}
		if err != nil {
			return nil, nil, err
		}
	}
	err := parts.Close()
	return textproto.MIMEHeader{"Content-Type": {"multipart/alternative; boundary=" + parts.Boundary()}}, b.Bytes(), err
}

func writeText(w io.Writer, text string) error {
	q := quotedprintable.NewWriter(w)
	_, err := io.WriteString(q, text)
	return errors.Join(err, q.Close())
}

// writeFile writes data in lines of 76 letters, as emails have them.
func writeFile(w io.Writer, data []byte) error {
	text := base64.StdEncoding.EncodeToString(data)
	for text != "" {
		n := min(76, len(text))
		if _, err := io.WriteString(w, text[:n]+"\r\n"); err != nil {
			return err
		}
		text = text[n:]
	}
	return nil
}
