// SPDX-License-Identifier: AGPL-3.0-only

// Package mailboxtest is a made-up POP3 server for tests.
package mailboxtest

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
)

// Server has one mailbox.
type Server struct {
	User, Password string
	// NoTLS is a server that has no encryption. The others begin with it when they are asked to.
	NoTLS bool
	// Early is what somebody between the two puts behind the last answer in clear.
	Early string
	// Says answers a command in place of the server, if it is not empty.
	Says func(command string) string

	mu       sync.Mutex
	mails    map[string]string
	order    []string
	next     int
	commands []string
	port     int
}

// Start serves until the test ends.
func (s *Server) Start(t *testing.T, cert tls.Certificate) {
	t.Helper()
	conf := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	var l net.Listener
	for l == nil || s.port%1000 == 995 { // there, a client begins with encryption at once
		if l != nil {
			_ = l.Close()
		}
		var err error
		if l, err = (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		s.port = l.Addr().(*net.TCPAddr).Port
	}
	var all sync.WaitGroup
	t.Cleanup(func() { _ = l.Close(); all.Wait() })
	all.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			all.Go(func() {
				defer func() { _ = conn.Close() }()
				s.serve(conn, conf)
			})
		}
	})
}

// Port is where it listens.
func (s *Server) Port() int { return s.port }

// Put puts an email into the mailbox and returns its UID.
func (s *Server) Put(mail string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mails == nil {
		s.mails = map[string]string{}
	}
	s.next++
	uid := fmt.Sprintf("uid-%d", s.next)
	s.mails[uid], s.order = mail, append(s.order, uid)
	return uid
}

// Left returns the UIDs of what is still there.
func (s *Server) Left() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, uid := range s.order {
		if _, ok := s.mails[uid]; ok {
			out = append(out, uid)
		}
	}
	return out
}

// Commands returns what clients have said, without passwords that came encrypted.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *Server) serve(conn net.Conn, conf *tls.Config) {
	in := bufio.NewReader(conn)
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(conn, format+"\r\n", args...) }
	say("+OK made-up POP3")
	all := s.Left()
	gone := map[int]bool{}
	secure, user, signedIn := false, "", false
	for {
		text, err := in.ReadString('\n')
		if err != nil {
			return
		}
		text = strings.TrimRight(text, "\r\n")
		command, arg, _ := strings.Cut(text, " ")
		s.mu.Lock()
		if command == "PASS" && secure {
			text = "PASS …"
		}
		s.commands = append(s.commands, text)
		s.mu.Unlock()
		if s.Says != nil {
			if out := s.Says(text); out != "" {
				_, _ = conn.Write([]byte(out))
				continue
			}
		}
		n := 0
		_, _ = fmt.Sscan(arg, &n)
		if (command == "RETR" || command == "DELE" || command == "TOP") && (n < 1 || n > len(all) || gone[n]) {
			say("-ERR no such message")
			continue
		}
		if !signedIn && command != "STLS" && command != "USER" && command != "PASS" && command != "QUIT" {
			say("-ERR sign in first")
			continue
		}
		switch command {
		case "STLS":
			if s.NoTLS || secure {
				say("-ERR unknown command")
				continue
			}
			say("+OK begin%s", s.Early)
			conn = tls.Server(conn, conf)
			in, secure = bufio.NewReader(conn), true
		case "USER":
			user = arg
			say("+OK")
		case "PASS":
			if user != s.User || arg != s.Password {
				say("-ERR [AUTH] Invalid credentials")
				continue
			}
			signedIn = true
			say("+OK")
		case "LIST":
			say("+OK")
			for i, uid := range all {
				if !gone[i+1] {
					say("%d %d", i+1, len(s.mail(uid)))
				}
			}
			say(".")
		case "UIDL":
			say("+OK")
			for i, uid := range all {
				if !gone[i+1] {
					say("%d %s", i+1, uid)
				}
			}
			say(".")
		case "RETR":
			say("+OK")
			for l := range strings.SplitSeq(strings.TrimSuffix(s.mail(all[n-1]), "\r\n"), "\r\n") {
				if strings.HasPrefix(l, ".") {
					l = "." + l
				}
				say("%s", l)
			}
			say(".")
		case "TOP":
			head, _, _ := strings.Cut(s.mail(all[n-1]), "\r\n\r\n")
			say("+OK\r\n%s\r\n\r\n.", head)
		case "DELE":
			gone[n] = true
			say("+OK")
		case "QUIT":
			s.mu.Lock()
			for n := range gone {
				delete(s.mails, all[n-1])
			}
			s.mu.Unlock()
			say("+OK bye")
			return
		default:
			say("-ERR unknown command")
		}
	}
}

func (s *Server) mail(uid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mails[uid]
}
