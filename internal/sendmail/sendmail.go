// SPDX-License-Identifier: AGPL-3.0-only

// Package sendmail is the program by which PHP's mail() and many scripts send
// (ADR-0037, decision 16). It takes the options of the usual sendmail that
// matter, and hands the message to the mail server on this machine, which sees by
// the connection which project it is from.
package sendmail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strings"
	"time"
)

// Exit codes, as in sysexits.h: programs that call sendmail know them.
const (
	OK          = 0
	Usage       = 64
	DataError   = 65
	NoRecipient = 67
	Unavailable = 69
	Later       = 75
)

// Error is a failure with its exit code.
type Error struct {
	Code int
	Text string
}

func (e Error) Error() string { return e.Text }

// Options are what the arguments say.
type Options struct {
	// From is the envelope's sender; empty for that of the message.
	From string
	// Name is the sender's, for a message without From.
	Name string
	To   []string
	// FromHeaders adds the recipients that the message names.
	FromHeaders bool
	// DotEnds ends the message at a line with nothing but a dot.
	DotEnds bool
}

// valued are the options that have a value, attached to them or after them. That
// of -o is always attached.
const valued = "fFrBCNRhLOpXV"

// Parse reads the arguments of a call.
func Parse(args []string) (Options, error) {
	o := Options{DotEnds: true}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			o.To = append(o.To, args...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			o.To = append(o.To, a)
			continue
		}
		flag, value := a[1], a[2:]
		if strings.IndexByte(valued, flag) >= 0 && value == "" {
			if len(args) == 0 {
				return o, Error{Usage, "the option " + a + " needs a value"}
			}
			value, args = args[0], args[1:]
		}
		switch flag {
		case 't':
			o.FromHeaders = true
		case 'i':
			o.DotEnds = false
		case 'f', 'r':
			o.From = strings.Trim(value, "<> ")
		case 'F':
			o.Name = value
		case 'o':
			if value == "i" {
				o.DotEnds = false
			}
		case 'b':
			if value != "m" {
				return o, Error{Usage, "this sendmail only sends messages: -b" + value + " is something else"}
			}
		}
		// All others change nothing here, such as -v and -N.
	}
	return o, nil
}

// maxMessage is as much as the mail server takes, and a little more: it says so.
const maxMessage = 51 << 20

// Message is what is sent, and to whom.
type Message struct {
	From string
	To   []string
	Body []byte
}

// Read reads a message as a program writes it: with any ends of lines, and with
// headers or without.
func Read(in io.Reader, o Options, user string) (Message, error) {
	var b bytes.Buffer
	r := bufio.NewReader(io.LimitReader(in, maxMessage))
	for {
		line, err := r.ReadBytes('\n')
		text := bytes.TrimRight(line, "\r\n")
		if o.DotEnds && len(text) == 1 && text[0] == '.' {
			break
		}
		if len(line) > 0 {
			b.Write(text)
			b.WriteString("\r\n")
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return Message{}, err
			}
			break
		}
	}
	head, body := split(b.Bytes())
	m := Message{From: o.From, To: slices.Clone(o.To)}
	var kept bytes.Buffer
	from := ""
	for _, h := range head {
		name, value, _ := strings.Cut(h, ":")
		switch name = strings.ToLower(strings.TrimSpace(name)); {
		case name == "from" && from == "":
			from = addressOf(value)
		case (name == "to" || name == "cc" || name == "bcc") && o.FromHeaders:
			list, err := mail.ParseAddressList(unfold(value))
			if err != nil && strings.TrimSpace(value) != "" {
				return m, Error{DataError, "cannot read the addresses in " + textproto.CanonicalMIMEHeaderKey(name)}
			}
			for _, a := range list {
				m.To = append(m.To, a.Address)
			}
		}
		if name == "bcc" {
			continue // nobody is to see them
		}
		kept.WriteString(h)
	}
	if from == "" && !slices.ContainsFunc(head, func(h string) bool { return strings.EqualFold(strings.TrimSpace(before(h)), "from") }) {
		// The mail server puts an address of the project in its place.
		from = user + "@localhost"
		kept.WriteString("From: " + (&mail.Address{Name: o.Name, Address: from}).String() + "\r\n")
	}
	if m.From == "" {
		m.From = from
	}
	kept.WriteString("\r\n")
	kept.Write(body)
	m.Body = kept.Bytes()
	for i, to := range m.To {
		if a := addressOf(to); a != "" {
			m.To[i] = a
		}
	}
	if len(m.To) == 0 {
		return m, Error{NoRecipient, "the message is to nobody"}
	}
	return m, nil
}

func before(header string) string { name, _, _ := strings.Cut(header, ":"); return name }

// split parts a message into its headers, each with its following lines, and the
// rest. A message that begins with something else has none.
func split(b []byte) (head []string, body []byte) {
	for len(b) > 0 {
		line, rest, _ := bytes.Cut(b, []byte("\r\n"))
		switch {
		case len(line) == 0:
			return head, rest
		case (line[0] == ' ' || line[0] == '\t') && len(head) > 0:
			head[len(head)-1] += string(line) + "\r\n"
		case isHeader(line):
			head = append(head, string(line)+"\r\n")
		default:
			return head, b
		}
		b = rest
	}
	return head, nil
}

func isHeader(line []byte) bool {
	name, _, ok := bytes.Cut(line, []byte(":"))
	return ok && len(name) > 0 && !bytes.ContainsFunc(bytes.TrimRight(name, " \t"), func(r rune) bool { return r <= ' ' || r >= 0x7f })
}

func unfold(s string) string { return strings.Join(strings.Fields(s), " ") }

// addressOf is the first address in a text, or empty.
func addressOf(text string) string {
	list, err := mail.ParseAddressList(unfold(text))
	if err != nil || len(list) == 0 {
		return ""
	}
	return list[0].Address
}

// waits is how long the mail server may take for all of it.
const waits = 5 * time.Minute

// Send hands a message to the mail server at an address.
func Send(ctx context.Context, at string, m Message) error {
	c, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", at)
	if err != nil {
		return Error{Unavailable, "there is no mail server here: add a domain under Email in the panel (" + err.Error() + ")"}
	}
	_ = c.SetDeadline(time.Now().Add(waits))
	s, err := smtp.NewClient(c, "localhost")
	if err != nil {
		_ = c.Close()
		return said(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Hello("localhost"); err != nil {
		return said(err)
	}
	if err := s.Mail(m.From); err != nil {
		return said(err)
	}
	var refused []error
	for _, to := range m.To {
		if err := s.Rcpt(to); err != nil {
			refused = append(refused, fmt.Errorf("%s: %w", to, err))
		}
	}
	if len(refused) == len(m.To) {
		return said(refused[0])
	}
	w, err := s.Data()
	if err != nil {
		return said(err)
	}
	if _, err := w.Write(m.Body); err != nil {
		return said(err)
	}
	if err := w.Close(); err != nil {
		return said(err)
	}
	_ = s.Quit()
	if len(refused) > 0 {
		return said(refused[0]) // the others have it
	}
	return nil
}

// said is an answer of the mail server's with the exit code that goes with it.
func said(err error) error {
	code, text := Later, err.Error()
	if e := (*textproto.Error)(nil); errors.As(err, &e) {
		text = strings.Replace(text, e.Error(), fmt.Sprintf("%d %s", e.Code, e.Msg), 1)
		if e.Code >= 500 {
			code = Unavailable
		}
	}
	return Error{code, "the mail server does not take it: " + text}
}
