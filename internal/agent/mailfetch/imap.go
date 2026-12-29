// SPDX-License-Identifier: AGPL-3.0-only

package mailfetch

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A little IMAP (RFC 9051), for what Dovecot does not say well or at all: whether the
// server is there, what it has against the password, and how it calls its folders.
// Dovecot fetches. The server may say anything, so all of it has limits.

const (
	// patience is how long the server may take for an answer.
	patience = 60 * time.Second
	// maxLine is for a line with all that comes in it, and maxLines for an answer.
	maxLine, maxLines = 64 << 10, 20_000
)

// says is a refusal in the server's own words.
type says string

func (s says) Error() string { return string(s) }

type client struct {
	c net.Conn
	r *bufio.Reader
	n int
}

func newClient(c net.Conn) *client { return &client{c: c, r: bufio.NewReaderSize(c, 4096)} }

// line reads a line. What comes as a counted text stands in it in quotes.
func (c *client) line() (string, error) {
	var out bytes.Buffer
	for {
		for {
			part, err := c.r.ReadSlice('\n')
			out.Write(part)
			if out.Len() > maxLine {
				return "", errors.New("the server sends lines without an end")
			}
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) {
				return "", err
			}
		}
		s := strings.TrimRight(out.String(), "\r\n")
		i, n := counts(s)
		if i < 0 {
			return s, nil
		}
		if n > maxLine {
			return "", errors.New("the server sends more than was asked for")
		}
		text := make([]byte, n)
		if _, err := io.ReadFull(c.r, text); err != nil {
			return "", err
		}
		out.Reset()
		out.WriteString(s[:i] + quoted(string(text)))
	}
}

// counts returns where at the end of a line stands how many bytes follow, such as {12},
// and how many; the place is negative if nothing stands there.
func counts(s string) (at, n int) {
	at = strings.LastIndexByte(s, '{')
	if at < 0 || !strings.HasSuffix(s, "}") {
		return -1, 0
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(s[at+1:], "}"), "+"))
	if err != nil || n < 0 {
		return -1, 0
	}
	return at, n
}

func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// greet reads the first line.
func (c *client) greet() error {
	if err := c.c.SetDeadline(time.Now().Add(patience)); err != nil {
		return err
	}
	l, err := c.line()
	if err != nil {
		return err
	}
	switch word, rest, _ := strings.Cut(strings.TrimPrefix(l, "* "), " "); {
	case !strings.HasPrefix(l, "* "):
		return errors.New("what answers there is no mail server for IMAP")
	case strings.EqualFold(word, "OK"), strings.EqualFold(word, "PREAUTH"):
		return nil
	case strings.EqualFold(word, "BYE"):
		return says(rest)
	}
	return errors.New("what answers there is no mail server for IMAP")
}

// do sends a command, whose texts go as counted ones: they may have any character.
// It returns the lines of the answer without those that end it.
func (c *client) do(command string, texts ...string) ([]string, error) {
	if err := c.c.SetDeadline(time.Now().Add(patience)); err != nil {
		return nil, err
	}
	c.n++
	tag := "ik" + strconv.Itoa(c.n)
	send := tag + " " + command
	var lines []string
	for {
		if len(texts) > 0 {
			send += fmt.Sprintf(" {%d}", len(texts[0]))
		}
		if _, err := io.WriteString(c.c, send+"\r\n"); err != nil {
			return nil, err
		}
		again := false
		for !again {
			l, err := c.line()
			if err != nil {
				return nil, err
			}
			switch {
			case strings.HasPrefix(l, tag+" "):
				word, rest, _ := strings.Cut(l[len(tag)+1:], " ")
				if strings.EqualFold(word, "OK") && len(texts) == 0 {
					return lines, nil
				}
				return nil, says(rest)
			case strings.HasPrefix(l, "+") && len(texts) > 0:
				send, texts, again = texts[0], texts[1:], true
			case strings.HasPrefix(l, "* "):
				if lines = append(lines, l[2:]); len(lines) > maxLines {
					return nil, errors.New("the server sends more than was asked for")
				}
			default:
				return nil, errors.New("the server does not speak IMAP as it should")
			}
		}
	}
}

// folders is how a server calls them.
type folders struct {
	// Prefix is before all of the mailbox's own but the inbox, without what separates
	// names, such as INBOX. Others are the beginnings of those of other people.
	Prefix string
	Others []string
}

// names asks how the folders are called.
func (c *client) names() (folders, error) {
	var out folders
	lines, err := c.do("CAPABILITY")
	if err != nil {
		return out, err
	}
	if slices.ContainsFunc(lines, func(l string) bool {
		return strings.HasPrefix(l, "CAPABILITY ") && slices.Contains(strings.Fields(strings.ToUpper(l)), "NAMESPACE")
	}) {
		if lines, err = c.do("NAMESPACE"); err != nil {
			return out, err
		}
		for _, l := range lines {
			if rest, ok := strings.CutPrefix(l, "NAMESPACE "); ok {
				return namespaces(rest), nil
			}
		}
	}
	if lines, err = c.do(`LIST "" "*"`); err != nil {
		return out, err
	}
	return listed(lines), nil
}

// namespaces reads what a server says of them: the mailbox's own, other people's, and
// shared ones, each a list of beginnings with what separates names.
func namespaces(s string) folders {
	var out folders
	all, _ := parse(s, 0)
	for i, kind := range all {
		for _, one := range kind.list {
			if len(one.list) < 1 {
				continue
			}
			prefix, separator := one.list[0].text, ""
			if len(one.list) > 1 {
				separator = one.list[1].text
			}
			switch prefix = strings.TrimSuffix(prefix, separator); {
			case i == 0 && len(kind.list) == 1:
				out.Prefix = prefix
			case i > 0 && prefix != "":
				if separator != "" {
					prefix = strings.ReplaceAll(prefix, separator, "/")
				}
				out.Others = append(out.Others, prefix)
			}
		}
	}
	return out
}

// listed looks whether all folders are below the inbox.
func listed(lines []string) folders {
	below := 0
	for _, l := range lines {
		rest, ok := strings.CutPrefix(l, "LIST ")
		if !ok {
			continue
		}
		all, _ := parse(rest, 0)
		if len(all) < 3 || strings.EqualFold(all[2].text, "INBOX") {
			continue
		}
		if name := all[2].text; all[1].text == "" || !strings.HasPrefix(strings.ToUpper(name), "INBOX"+all[1].text) {
			return folders{}
		}
		below++
	}
	if below == 0 {
		return folders{}
	}
	return folders{Prefix: "INBOX"}
}

// item is a word, a text in quotes, or a list in parentheses.
type item struct {
	text string
	list []item
}

// parse reads items up to a closing parenthesis, and returns how far it came. Nothing
// that we ask for is nested deeply.
func parse(s string, depth int) (out []item, read int) {
	for i := 0; i < len(s); {
		switch s[i] {
		case ' ':
			i++
		case ')':
			return out, i + 1
		case '(':
			if depth > 10 {
				return out, len(s)
			}
			list, n := parse(s[i+1:], depth+1)
			out = append(out, item{list: list})
			i += n + 1
		case '"':
			var b strings.Builder
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
			}
			out = append(out, item{text: b.String()})
			i++
		default:
			end := i + strings.IndexAny(s[i:], " ()")
			if end < i {
				end = len(s)
			}
			word := s[i:end]
			if strings.EqualFold(word, "NIL") {
				word = ""
			}
			out = append(out, item{text: word})
			i = end
		}
	}
	return out, len(s)
}
