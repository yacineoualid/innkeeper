// SPDX-License-Identifier: AGPL-3.0-only

// Package mailertest is a small SMTP relay for tests.
package mailertest

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// Relay is a relay on localhost.
type Relay struct {
	Port int
	// Roots trust its certificate.
	Roots *x509.CertPool
	conf  *tls.Config

	mu     sync.Mutex
	how    How
	emails []Email
}

// How is how a relay behaves.
type How struct {
	// User and Password are who may send; Ways how they prove it.
	User, Password, Ways string
	// Plain has it offer no encryption.
	Plain bool
	// Refuse answers a command that starts with a key with its value.
	Refuse map[string]string
}

// Set changes how it behaves from the next connection on.
func (r *Relay) Set(change func(*How)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.how.Refuse = maps.Clone(r.how.Refuse)
	change(&r.how)
}

// How returns how it behaves.
func (r *Relay) How() How {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.how
}

// Email is one that the relay took.
type Email struct {
	From, To string
	Header   mail.Header
	// Text is what it says. With files, it is all of it, as it came.
	Text string
	// HTML is its other form, if it has one and no files.
	HTML string
}

// New starts a relay for localhost, with a certificate for names, or else for
// localhost and 127.0.0.1. TLS starts at once if direct is set, on a port that ends in 465.
func New(t testing.TB, direct bool, names ...string) *Relay {
	t.Helper()
	hosts, ips := names, []net.IP(nil)
	if len(names) == 0 {
		hosts, ips = []string{"localhost"}, []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	r := &Relay{Roots: x509.NewCertPool(), how: How{User: "innkeeper", Password: "s3cret", Ways: "PLAIN LOGIN", Refuse: map[string]string{}}}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mailertest"}, DNSNames: hosts, IPAddresses: ips,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	r.Roots.AddCert(cert)
	r.conf = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}

	ln, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test's
	for n := 20465; direct && n < 65000; n += 1000 {
		if err == nil {
			_ = ln.Close()
		}
		if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", n)); err == nil { //nolint:noctx // a test's
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	r.Port = ln.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // it is one
	if !direct && r.Port%1000 == 465 {
		// By chance, one where TLS is expected to start at once. While it is
		// held, the next is another.
		defer func() { _ = ln.Close() }()
		return New(t, direct, names...)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				how := r.How()
				if direct && !how.Plain {
					conn = tls.Server(conn, r.conf)
				}
				r.talk(conn, how, direct && !how.Plain)
			}()
		}
	}()
	return r
}

// Emails returns those that it took so far.
func (r *Relay) Emails() []Email {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Email(nil), r.emails...)
}

func (r *Relay) talk(conn net.Conn, how How, secure bool) {
	in := textproto.NewReader(bufio.NewReader(conn))
	say := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
	signedIn := how.User == ""
	var e Email
	say("220 localhost mailertest")
	for {
		line, err := in.ReadLine()
		if err != nil {
			return
		}
		refused := false
		for start, answer := range how.Refuse {
			if strings.HasPrefix(line, start) {
				say(answer)
				refused = true
			}
		}
		word, rest, _ := strings.Cut(line, " ")
		switch word = strings.ToUpper(word); {
		case refused:
		case word == "EHLO":
			offers := []string{"localhost greets " + rest}
			if !secure && !how.Plain {
				offers = append(offers, "STARTTLS")
			}
			if secure && how.User != "" {
				offers = append(offers, "AUTH "+how.Ways)
			}
			for _, o := range offers {
				say("250-" + o)
			}
			say("250 8BITMIME")
		case word == "STARTTLS":
			say("220 go on")
			s := tls.Server(conn, r.conf)
			conn, secure = s, true
			in = textproto.NewReader(bufio.NewReader(conn))
		case word == "AUTH":
			way, first, _ := strings.Cut(rest, " ")
			read := func(ask string) string {
				say("334 " + base64.StdEncoding.EncodeToString([]byte(ask)))
				l, _ := in.ReadLine()
				b, _ := base64.StdEncoding.DecodeString(l)
				return string(b)
			}
			got := ""
			if way == "LOGIN" {
				got = "\x00" + read("Username:") + "\x00" + read("Password:")
			} else {
				b, _ := base64.StdEncoding.DecodeString(first)
				got = string(b)
			}
			if signedIn = got == "\x00"+how.User+"\x00"+how.Password; signedIn {
				say("235 2.7.0 welcome")
			} else {
				say("535 5.7.8 Authentication failed")
			}
		case !signedIn || !secure:
			say("530 5.7.0 Sign in first")
		case word == "MAIL":
			e = Email{From: between(rest)}
			say("250 ok")
		case word == "RCPT":
			e.To = between(rest)
			say("250 ok")
		case word == "DATA":
			say("354 go on")
			m, err := mail.ReadMessage(in.DotReader())
			if err != nil {
				say("554 " + err.Error())
				continue
			}
			body := m.Body
			if m.Header.Get("Content-Transfer-Encoding") == "quoted-printable" {
				body = quotedprintable.NewReader(body)
			}
			text, _ := io.ReadAll(body)
			e.Header, e.Text = m.Header, strings.ReplaceAll(string(text), "\r\n", "\n")
			if kind, params, _ := mime.ParseMediaType(m.Header.Get("Content-Type")); kind == "multipart/alternative" {
				e.Text, e.HTML = forms(text, params["boundary"])
			}
			r.mu.Lock()
			r.emails = append(r.emails, e)
			r.mu.Unlock()
			say("250 taken")
		case word == "QUIT":
			say("221 bye")
			return
		default:
			say("502 what?")
		}
	}
}

// forms are the plain text of an email, and its HTML.
func forms(body []byte, boundary string) (text, html string) {
	parts := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		p, err := parts.NextPart() // it undoes quoted-printable
		if err != nil {
			return text, html
		}
		b, _ := io.ReadAll(p)
		s := strings.ReplaceAll(string(b), "\r\n", "\n")
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			html = s
		} else {
			text = s
		}
	}
}

func between(s string) string {
	_, s, _ = strings.Cut(s, "<")
	s, _, _ = strings.Cut(s, ">")
	return s
}
