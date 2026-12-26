// SPDX-License-Identifier: AGPL-3.0-only

package sendmail

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for args, want := range map[string]Options{
		"-t -i":                           {FromHeaders: true},
		"-t":                              {FromHeaders: true, DotEnds: true},
		"-oi -f bounce@example.com a@b.c": {From: "bounce@example.com", To: []string{"a@b.c"}},
		"-fbounce@example.com -oi -- -a":  {From: "bounce@example.com", To: []string{"-a"}},
		"-i -r <x@example.com> -F Shop -N never -v -odb a@b.c d@e.f": {From: "x@example.com", Name: "Shop", To: []string{"a@b.c", "d@e.f"}},
		"-bm -oem -oi a@b.c": {To: []string{"a@b.c"}},
	} {
		got, err := Parse(strings.Fields(args))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", args, got, err, want)
		}
	}
	for _, bad := range []string{"-f", "-bs", "-bd", "-bp"} {
		if _, err := Parse([]string{bad}); err == nil {
			t.Errorf("%s is taken", bad)
		}
	}
}

func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		o        Options
		from, to string
		body     string
		code     int
	}{
		{
			"as PHP calls it", "To: Anna <anna@example.com>\nSubject: hi\nX-PHP-Originating-Script: 100:a.php\nFrom: Shop <shop@example.com>\nBcc: secret@example.com\n\nHello\n.\nstill\n",
			Options{FromHeaders: true},
			"shop@example.com", "anna@example.com secret@example.com",
			"To: Anna <anna@example.com>\r\nSubject: hi\r\nX-PHP-Originating-Script: 100:a.php\r\nFrom: Shop <shop@example.com>\r\n\r\nHello\r\n.\r\nstill\r\n", 0,
		},
		{
			"with a dot at its end, and CRLF", "Subject: hi\r\nFrom: a@example.com\r\n\r\nHello\r\n.\r\nnot this\r\n",
			Options{DotEnds: true, To: []string{"b@example.com"}, From: "bounce@example.com"},
			"bounce@example.com", "b@example.com", "Subject: hi\r\nFrom: a@example.com\r\n\r\nHello\r\n", 0,
		},
		{
			"without any headers", "just a text\nwith: a colon\n",
			Options{To: []string{"Bert <b@example.com>"}, Name: "Cron"},
			"shop@localhost", "b@example.com",
			"From: \"Cron\" <shop@localhost>\r\n\r\njust a text\r\nwith: a colon\r\n", 0,
		},
		{
			"with recipients on several lines", "to: a@example.com,\n\tb@example.com\ncc: c@example.com\nsubject: x\n\n",
			Options{FromHeaders: true},
			"shop@localhost", "a@example.com b@example.com c@example.com",
			"to: a@example.com,\r\n\tb@example.com\r\ncc: c@example.com\r\nsubject: x\r\nFrom: <shop@localhost>\r\n\r\n", 0,
		},
		{"to nobody", "Subject: x\n\nhi\n", Options{FromHeaders: true}, "", "", "", NoRecipient},
		{"to nonsense", "To: @@\n\nhi\n", Options{FromHeaders: true}, "", "", "", DataError},
		{"nothing", "", Options{To: []string{"a@example.com"}}, "shop@localhost", "a@example.com", "From: <shop@localhost>\r\n\r\n", 0},
	} {
		m, err := Read(strings.NewReader(tc.in), tc.o, "shop")
		if e := (Error{}); tc.code != 0 {
			if !errors.As(err, &e) || e.Code != tc.code {
				t.Errorf("%s: %v, want code %d", tc.name, err, tc.code)
			}
			continue
		}
		if err != nil || m.From != tc.from || strings.Join(m.To, " ") != tc.to || string(m.Body) != tc.body {
			t.Errorf("%s: %v, from %q to %q\n%s", tc.name, err, m.From, m.To, m.Body)
		}
	}
}

// server is a mail server that answers as answers say, by the beginning of a
// command, and otherwise that all is well.
func server(t *testing.T, answers map[string]string) (at string, heard func() string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	all := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		var b strings.Builder
		_, _ = fmt.Fprint(c, "220 ready\r\n")
		in, data := bufio.NewScanner(c), false
		for in.Scan() {
			l := in.Text()
			b.WriteString(l + "\n")
			if data && l != "." {
				continue
			}
			answer := "250 ok"
			if !data && l == "DATA" {
				answer = "354 go on"
			}
			data = !data && l == "DATA"
			for begins, a := range answers {
				if strings.HasPrefix(l, begins) {
					answer = a
				}
			}
			_, _ = fmt.Fprint(c, answer+"\r\n")
			if l == "QUIT" {
				break
			}
		}
		all <- b.String()
	}()
	return ln.Addr().String(), func() string { return <-all }
}

func TestSend(t *testing.T) {
	m := Message{From: "shop@example.com", To: []string{"a@example.com", "b@example.com"}, Body: []byte("Subject: hi\r\n\r\n.dot\r\n")}
	at, heard := server(t, nil)
	if err := Send(t.Context(), at, m); err != nil {
		t.Error(err)
	}
	if got, want := heard(), "EHLO localhost\nMAIL FROM:<shop@example.com>\nRCPT TO:<a@example.com>\nRCPT TO:<b@example.com>\nDATA\nSubject: hi\n\n..dot\n.\nQUIT\n"; got != want {
		t.Errorf("said\n%s", got)
	}
	for _, tc := range []struct {
		answers map[string]string
		code    int
		says    string
	}{
		{map[string]string{"RCPT TO:<b": "550 5.1.1 nobody"}, Unavailable, "b@example.com: 550 5.1.1 nobody"},
		{map[string]string{"RCPT": "450 4.7.1 shop has written to 500 in an hour"}, Later, "has written to 500"},
		{map[string]string{"MAIL": "550 5.7.1 This project may not send mail"}, Unavailable, "may not send"},
		{map[string]string{".": "552 5.3.4 too large"}, Unavailable, "too large"},
	} {
		at, _ := server(t, tc.answers)
		err := Send(t.Context(), at, m)
		if e := (Error{}); !errors.As(err, &e) || e.Code != tc.code || !strings.Contains(e.Text, tc.says) {
			t.Errorf("%v: %v, want code %d with %q", tc.answers, err, tc.code, tc.says)
		}
	}
	if err := Send(t.Context(), "127.0.0.1:1", m); err == nil || !strings.Contains(err.Error(), "there is no mail server here") {
		t.Errorf("without a mail server: %v", err)
	}
}
