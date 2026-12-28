// SPDX-License-Identifier: AGPL-3.0-only

// Package mailbox fetches emails from a mailbox, and reads them (ADR-0054, decisions 9 to 17).
// What it reads was written by strangers, for whoever answers them. So there is a limit for
// everything, and nothing but text and files comes out of it.
package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const (
	// DefaultPort is that of POP3 with TLS from the start.
	DefaultPort = 995

	dialTimeout = 10 * time.Second
	// sessionTimeout bounds a visit. What is left then comes with the next one.
	sessionTimeout = 5 * time.Minute
	// largestList bounds what the server says of what it has: some 50,000 emails.
	largestList = 4 << 20
	// aLine bounds an answer.
	aLine = 4 << 10
)

// Account is a mailbox at a POP3 server.
type Account struct {
	Host string
	// Port is 995, where TLS begins at once, or another one, where it begins with STLS.
	Port           int
	User, Password string
	// Roots are the certificate authorities to trust; nil means the system's.
	Roots *x509.CertPool
}

// Error is why a mailbox cannot be read, for people.
type Error struct {
	// Reason is a sentence.
	Reason string
	// Final says that trying again soon does not help.
	Final bool
}

func (e *Error) Error() string { return e.Reason }

// Entry is an email in the mailbox.
type Entry struct {
	// Number is only good for this visit, and UID for as long as the email is there.
	Number int
	UID    string
	Size   int64
}

// Visit is a connection to a mailbox, for one program at a time.
type Visit struct {
	host string
	conn net.Conn
	text *textproto.Reader
	from *io.LimitedReader
	stop func() bool
}

// over goes on with another connection. What is read has a limit from here on.
func (v *Visit) over(conn net.Conn) {
	v.conn = conn
	v.from = &io.LimitedReader{R: conn, N: aLine}
	v.text = textproto.NewReader(bufio.NewReader(v.from))
}

// Open connects to a mailbox and signs in, always encrypted. Its error is an *Error, or that of ctx.
func Open(ctx context.Context, a Account) (*Visit, error) {
	at := net.JoinHostPort(a.Host, strconv.Itoa(a.Port))
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", at)
	if err != nil {
		return nil, dialError(a, err)
	}
	_ = conn.SetDeadline(time.Now().Add(sessionTimeout))
	raw := conn
	v := &Visit{host: a.Host, stop: context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })}
	conf := &tls.Config{ServerName: a.Host, MinVersion: tls.VersionTLS12, RootCAs: a.Roots}
	fail := func(err error) (*Visit, error) {
		v.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if a.Port%1000 == 995 {
		secure := tls.Client(conn, conf)
		if err := secure.HandshakeContext(ctx); err != nil {
			v.conn = conn
			return fail(tlsError(a.Host, err))
		}
		conn = secure
	}
	v.over(conn)
	if _, err := v.answer("greet us"); err != nil {
		return fail(err)
	}
	if conn == raw {
		if _, err := v.ask("begin with encryption", "STLS"); err != nil {
			return fail(&Error{Reason: fmt.Sprintf("%s offers no encryption on port %d, so it did not get the password. Try port 995.", a.Host, a.Port), Final: true})
		}
		secure := tls.Client(conn, conf)
		if err := secure.HandshakeContext(ctx); err != nil {
			return fail(tlsError(a.Host, err))
		}
		// What came before the encryption, and was not read, does not count.
		v.over(secure)
	}
	if strings.ContainsAny(a.User+a.Password, "\r\n\x00") {
		return fail(&Error{Reason: "The user name and the password have to be on one line each.", Final: true})
	}
	if _, err := v.ask("take the user name", "USER "+a.User); err != nil {
		return fail(err)
	}
	if _, err := v.ask("let us in with this user name and password", "PASS "+a.Password); err != nil {
		return fail(err)
	}
	return v, nil
}

// answer reads whether the server did something.
func (v *Visit) answer(what string) (string, error) {
	v.from.N = max(v.from.N, aLine)
	line, err := v.text.ReadLine()
	if err != nil {
		return "", v.broken(err)
	}
	if rest, ok := strings.CutPrefix(line, "+OK"); ok {
		return strings.TrimSpace(rest), nil
	}
	said := clip(strings.TrimPrefix(line, "-ERR"))
	e := &Error{Reason: fmt.Sprintf("%s did not %s", v.host, what), Final: strings.HasPrefix(line, "-ERR")}
	// Two programs cannot read a mailbox at once (RFC 2449).
	if strings.Contains(said, "[IN-USE]") || strings.Contains(said, "[LOGIN-DELAY]") || strings.Contains(said, "[SYS/TEMP]") {
		e.Final = false
	}
	if said != "" {
		e.Reason += ": " + said
	}
	e.Reason += "."
	return "", e
}

func (v *Visit) ask(what, command string) (string, error) {
	if _, err := io.WriteString(v.conn, command+"\r\n"); err != nil {
		return "", v.broken(err)
	}
	return v.answer(what)
}

// lines reads an answer of several lines, up to most bytes.
func (v *Visit) lines(what, command string, most int64) ([]byte, error) {
	if _, err := v.ask(what, command); err != nil {
		return nil, err
	}
	v.from.N = most
	out, err := io.ReadAll(v.text.DotReader())
	if err != nil {
		return nil, v.broken(err)
	}
	return out, nil
}

// List returns what is in the mailbox.
func (v *Visit) List() ([]Entry, error) {
	sizes, err := v.lines("list its emails", "LIST", largestList)
	if err != nil {
		return nil, err
	}
	names, err := v.lines("name its emails", "UIDL", largestList)
	if err != nil {
		return nil, err
	}
	of := map[int]int64{}
	for line := range strings.Lines(string(sizes)) {
		n, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		number, err := strconv.Atoi(n)
		size, err2 := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err == nil && err2 == nil {
			of[number] = size
		}
	}
	var out []Entry
	for line := range strings.Lines(string(names)) {
		n, uid, _ := strings.Cut(strings.TrimSpace(line), " ")
		number, err := strconv.Atoi(n)
		size, known := of[number]
		// RFC 1939 has 1 to 70 letters; some servers have more.
		if err != nil || !known || uid == "" || len(uid) > 255 {
			continue
		}
		out = append(out, Entry{Number: number, UID: uid, Size: size})
	}
	return out, nil
}

// Fetch returns an email as it came, with the ends of its lines as emails have them.
func (v *Visit) Fetch(e Entry) ([]byte, error) {
	// A server counts the ends of lines in its own way, and dots at their beginning are doubled.
	raw, err := v.lines("send an email", "RETR "+strconv.Itoa(e.Number), e.Size+e.Size/8+aLine)
	if err != nil {
		return nil, err
	}
	return bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n")), nil
}

// Top returns the header of an email, for one that is too large to be fetched.
func (v *Visit) Top(e Entry) ([]byte, error) {
	raw, err := v.lines("send the beginning of an email", "TOP "+strconv.Itoa(e.Number)+" 0", maxHeader+aLine)
	if err != nil {
		return nil, err
	}
	return bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n")), nil
}

// Delete marks an email. It is deleted once Done has gone well.
func (v *Visit) Delete(e Entry) error {
	_, err := v.ask("delete an email", "DELE "+strconv.Itoa(e.Number))
	return err
}

// Done ends a visit, and has the server delete what was marked.
func (v *Visit) Done() error {
	defer v.Close()
	_, err := v.ask("end the visit", "QUIT")
	return err
}

// Close ends a visit without that.
func (v *Visit) Close() {
	v.stop()
	if v.conn != nil {
		_ = v.conn.Close()
	}
}

func (v *Visit) broken(err error) error {
	var timeout net.Error
	switch {
	case v.from.N <= 0:
		return &Error{Reason: v.host + " sent more than it said."}
	case errors.As(err, &timeout) && timeout.Timeout():
		return &Error{Reason: v.host + " did not answer in time."}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return &Error{Reason: v.host + " closed the connection."}
	}
	return &Error{Reason: v.host + " broke off: " + clip(err.Error()) + "."}
}

func dialError(a Account, err error) error {
	at := net.JoinHostPort(a.Host, strconv.Itoa(a.Port))
	var dns *net.DNSError
	var timeout net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &dns):
		return &Error{Reason: fmt.Sprintf("The name %s could not be looked up. Check how it is written.", a.Host)}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &Error{Reason: fmt.Sprintf("Nothing listens at %s. POP3 may have to be turned on there first.", at)}
	case errors.As(err, &timeout) && timeout.Timeout():
		return &Error{Reason: at + " did not answer."}
	}
	return &Error{Reason: fmt.Sprintf("%s could not be reached: %s.", at, clip(err.Error()))}
}

func tlsError(host string, err error) error {
	var name x509.HostnameError
	var issuer x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &name):
		return &Error{Reason: fmt.Sprintf("The certificate is not for the name %s, so it did not get the password. Use the name that your provider writes in its instructions.", host), Final: true}
	case errors.As(err, &issuer), errors.As(err, &invalid):
		return &Error{Reason: fmt.Sprintf("The certificate of %s is not valid, so it did not get the password.", host), Final: true}
	}
	return &Error{Reason: fmt.Sprintf("%s did not begin with encryption: %s.", host, clip(err.Error()))}
}

// clip makes foreign text fit into a message: one line, not too long.
func clip(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return strings.TrimRight(s, ".")
}
