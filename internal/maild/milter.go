// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"time"
)

// Postfix shows each message to its filters by Sendmail's milter protocol: a
// length, a letter and data, and an answer in the same form. This is the part of
// it that ik-mail needs. The libraries for Go that there are forget who is
// connected once a connection's first message is over.
const (
	cmdAbort     = 'A'
	cmdBody      = 'B'
	cmdConnect   = 'C'
	cmdMacro     = 'D'
	cmdBodyEnd   = 'E'
	cmdHelo      = 'H'
	cmdQuitNew   = 'K'
	cmdHeader    = 'L'
	cmdMail      = 'M'
	cmdHeaderEnd = 'N'
	cmdNegotiate = 'O'
	cmdQuit      = 'Q'
	cmdRcpt      = 'R'
	cmdData      = 'T'
	cmdUnknown   = 'U'

	sayAccept   = 'a'
	sayContinue = 'c'
	sayReply    = 'y'
	sayTemp     = 't'
	// sayDiscard has Postfix take a message and throw it away.
	sayDiscard = 'd'

	doAddHeader    = 'h'
	doInsertHeader = 'i'
	doChangeHeader = 'm'
	doChangeFrom   = 'e'

	// What ik-mail may do to a message: add and change headers, and change the
	// sender.
	mayAddHeaders, mayChangeHeaders, mayChangeFrom = 0x01, 0x10, 0x40
	// What it need not be told of, and that headers get no answer each.
	noUnknown, noData, noHeaderReply = 0x100, 0x200, 0x80

	milterVersion = 6
	maxPacket     = 1 << 20
	// maxHeaders is how large a message's headers may be together.
	maxHeaders = 1 << 20
	// idle is how long Postfix may say nothing. It closes connections itself
	// long before.
	idle = 10 * time.Minute
)

// verdict is what is said about a message, or a part of it.
type verdict struct {
	say  byte
	text string // of a reply, such as "550 5.7.1 No."
}

var (
	goOn   = verdict{say: sayContinue}
	letGo  = verdict{say: sayAccept} // and show no more of this message
	tryNow = verdict{say: sayTemp}
)

func refuse(format string, args ...any) verdict {
	return verdict{say: sayReply, text: fmt.Sprintf(format, args...)}
}

// client is who is connected to Postfix.
type client struct {
	from   netip.AddrPort
	server netip.AddrPort
	// name is what the address leads back to, and helo what it calls itself.
	name, helo string
}

// header is a line of a message's head.
type header struct{ name, value string }

// change is what happens to a message once all of it was seen.
type change struct {
	// sender replaces the envelope's, unless it is empty.
	sender string
	// from replaces the first From, and is added to a message without one.
	from  string
	first bool // there was one
	add   []header
	// remove are headers that go, the last first.
	remove []place
	// signature goes to the top.
	signature string
}

// place is the n-th header of a name.
type place struct {
	name string
	n    int
}

// letter is a message on its way, as a filter sees it.
type letter interface {
	sender(address string, macros map[string]string) verdict
	recipient(address string) verdict
	head(headers []header) verdict
	body(chunk []byte) error
	end(id string) (change, verdict)
	drop()
}

// session is a connection of Postfix's.
type session struct {
	conn   net.Conn
	macros map[byte]map[string]string
	client client
	new    func(client) letter

	letter  letter
	headers []header
	size    int
	quiet   bool // headers get no answer
}

func serveMilter(ln net.Listener, begin func(client) letter, log *slog.Logger) error {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			log.Warn("Postfix's messages", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			s := &session{conn: c, macros: map[byte]map[string]string{}, new: begin}
			defer func() { s.reset(); _ = c.Close() }()
			if err := s.serve(); err != nil && !errors.Is(err, io.EOF) {
				log.Warn("a connection of Postfix's ended", "error", err)
			}
		}()
	}
}

func (s *session) reset() {
	if s.letter != nil {
		s.letter.drop()
	}
	s.letter, s.headers, s.size = nil, nil, 0
}

func (s *session) serve() error {
	for {
		cmd, data, err := s.read()
		if err != nil {
			return err
		}
		if cmd == cmdQuit {
			return nil
		}
		if err := s.handle(cmd, data); err != nil {
			return err
		}
	}
}

func (s *session) read() (byte, []byte, error) {
	if err := s.conn.SetDeadline(time.Now().Add(idle)); err != nil {
		return 0, nil, err
	}
	var size [4]byte
	if _, err := io.ReadFull(s.conn, size[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > maxPacket {
		return 0, nil, fmt.Errorf("a packet of %d bytes", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(s.conn, b); err != nil {
		return 0, nil, err
	}
	return b[0], b[1:], nil
}

func (s *session) write(cmd byte, data []byte) error {
	b := make([]byte, 5, 5+len(data))
	binary.BigEndian.PutUint32(b, uint32(len(data)+1)) //nolint:gosec // short
	b[4] = cmd
	_, err := s.conn.Write(append(b, data...))
	return err
}

func (s *session) answer(v verdict) error {
	if v.say != sayReply {
		if v.say != sayContinue {
			s.reset()
		}
		return s.write(v.say, nil)
	}
	s.reset()
	return s.write(sayReply, append([]byte(v.text), 0))
}

// fields cuts data into its parts, each of which ends with a zero.
func fields(data []byte) []string {
	data = bytes.TrimSuffix(data, []byte{0})
	if len(data) == 0 {
		return nil
	}
	return strings.Split(string(data), "\x00")
}

func address(data []byte) string {
	f := fields(data)
	if len(f) == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(f[0], "<"), ">")
}

func (s *session) handle(cmd byte, data []byte) error {
	switch cmd {
	case cmdNegotiate:
		return s.negotiate(data)
	case cmdMacro:
		if len(data) == 0 {
			return errors.New("a macro without its command")
		}
		m, f := map[string]string{}, fields(data[1:])
		for i := 0; i+1 < len(f); i += 2 {
			m[strings.Trim(f[i], "{}")] = f[i+1]
		}
		s.macros[data[0]] = m
		return nil
	case cmdConnect:
		s.connected(data)
		return s.answer(goOn)
	case cmdAbort:
		s.reset()
		return nil
	case cmdQuitNew:
		s.reset()
		s.macros, s.client = map[byte]map[string]string{}, client{}
		return nil
	case cmdMail:
		s.reset()
		s.letter = s.new(s.client)
		return s.answer(s.letter.sender(address(data), s.macros[cmdMail]))
	case cmdRcpt:
		if s.letter == nil {
			return s.answer(goOn)
		}
		// A recipient who is refused does not end the message.
		if v := s.letter.recipient(address(data)); v.say == sayReply {
			return s.write(sayReply, append([]byte(v.text), 0))
		}
		return s.write(sayContinue, nil)
	case cmdHeader:
		return s.header(data)
	case cmdHeaderEnd:
		if s.letter == nil {
			return s.answer(goOn)
		}
		return s.answer(s.letter.head(s.headers))
	case cmdBody:
		if s.letter != nil {
			if err := s.letter.body(data); err != nil {
				return s.answer(tryNow)
			}
		}
		return s.answer(goOn)
	case cmdBodyEnd:
		return s.end(data)
	case cmdHelo:
		s.client.helo = address(data)
		return s.answer(goOn)
	case cmdData, cmdUnknown:
		return s.answer(goOn)
	}
	return fmt.Errorf("a command %q from Postfix, which nobody knows", cmd)
}

func (s *session) negotiate(data []byte) error {
	if len(data) < 12 {
		return errors.New("a greeting from Postfix that does not say what it can")
	}
	version, actions, steps := binary.BigEndian.Uint32(data), binary.BigEndian.Uint32(data[4:]), binary.BigEndian.Uint32(data[8:])
	const need = mayAddHeaders | mayChangeHeaders | mayChangeFrom
	if version < milterVersion || actions&need != need {
		return fmt.Errorf("version %d of the protocol, which allows %#x, is too little", version, actions)
	}
	steps &= noUnknown | noData | noHeaderReply
	s.quiet = steps&noHeaderReply != 0
	var b [12]byte
	binary.BigEndian.PutUint32(b[:], milterVersion)
	binary.BigEndian.PutUint32(b[4:], need)
	binary.BigEndian.PutUint32(b[8:], steps)
	return s.write(cmdNegotiate, b[:])
}

// connected keeps who is connected: a name, a letter for the kind of address, a
// port and the address.
func (s *session) connected(data []byte) {
	s.client = client{}
	i := bytes.IndexByte(data, 0)
	if i > 0 && data[0] != '[' {
		s.client.name = string(data[:i])
	}
	if i < 0 || len(data) < i+4 || data[i+1] != '4' && data[i+1] != '6' {
		return
	}
	port := binary.BigEndian.Uint16(data[i+2:])
	text, _, _ := strings.Cut(string(data[i+4:]), "\x00")
	ip, err := netip.ParseAddr(strings.TrimPrefix(text, "IPv6:"))
	if err != nil {
		return
	}
	s.client.from = netip.AddrPortFrom(ip.Unmap(), port)
	m := s.macros[cmdConnect]
	if at, err := netip.ParseAddrPort(net.JoinHostPort(m["daemon_addr"], m["daemon_port"])); err == nil {
		s.client.server = netip.AddrPortFrom(at.Addr().Unmap(), at.Port())
	}
}

func (s *session) header(data []byte) error {
	if f := fields(data); s.letter != nil && len(f) > 0 {
		h := header{name: f[0]}
		if len(f) > 1 {
			h.value = f[1]
		}
		s.size += len(data)
		if s.size > maxHeaders {
			return errors.New("the headers of a message are larger than 1 MiB")
		}
		s.headers = append(s.headers, h)
	}
	if s.quiet {
		return nil
	}
	return s.write(sayContinue, nil)
}

func (s *session) end(rest []byte) error {
	if s.letter == nil {
		return s.answer(goOn)
	}
	if len(rest) > 0 {
		if err := s.letter.body(rest); err != nil {
			return s.answer(tryNow)
		}
	}
	id := s.macros[cmdBodyEnd]["i"]
	if id == "" {
		id = s.macros[cmdMail]["i"]
	}
	c, v := s.letter.end(id)
	if v.say != sayContinue {
		return s.answer(v)
	}
	if err := s.change(c); err != nil {
		return err
	}
	s.reset()
	return s.write(sayContinue, nil)
}

func (s *session) change(c change) error {
	line := func(at uint32, h header) []byte {
		return append(binary.BigEndian.AppendUint32(nil, at), h.name+"\x00"+strings.ReplaceAll(h.value, "\r\n", "\n")+"\x00"...)
	}
	if c.sender != "" {
		if err := s.write(doChangeFrom, []byte("<"+c.sender+">\x00")); err != nil {
			return err
		}
	}
	if c.from != "" {
		do, data := byte(doChangeHeader), line(1, header{"From", c.from})
		if !c.first {
			do, data = doAddHeader, data[4:]
		}
		if err := s.write(do, data); err != nil {
			return err
		}
	}
	for _, p := range c.remove {
		data := binary.BigEndian.AppendUint32(nil, uint32(p.n)) //nolint:gosec // few
		if err := s.write(doChangeHeader, append(data, p.name+"\x00\x00"...)); err != nil {
			return err
		}
	}
	for _, h := range c.add {
		if err := s.write(doAddHeader, line(0, h)[4:]); err != nil {
			return err
		}
	}
	if c.signature != "" {
		return s.write(doInsertHeader, line(0, header{"DKIM-Signature", c.signature}))
	}
	return nil
}
