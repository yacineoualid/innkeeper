// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"
)

// The tables that Postfix asks for, by its socketmap protocol: netstrings with
// "table key", and an answer that begins with OK, NOTFOUND or TEMP. See
// socketmap_table(5).
const (
	// TableDomains has the domains whose mail ends here.
	TableDomains = "domains"
	// TableBoxes has the mailboxes.
	TableBoxes = "boxes"
	// TableAddresses says where an address leads.
	TableAddresses = "addresses"
	// TableAwaited has what is said to whoever brings mail for a domain that is to
	// be here and leads elsewhere yet: come again later.
	TableAwaited = "awaited"
	// TableForwarded has the way for mail that goes on from elsewhere to elsewhere,
	// by its sender, and TableSenders the sender with which it does.
	TableForwarded = "forwarded"
	TableSenders   = "senders"
)

// ForwardedTo is where forwarded mail comes in again, to get another sender.
const ForwardedTo = "forward:[127.0.0.1]:" + forwardedPort

// ForwardedPort is the port of ForwardedTo.
const (
	ForwardedPort = 10027
	forwardedPort = "10027"
)

// maxQuestion is how long a question of Postfix's may be.
const maxQuestion = 2048

// ask answers a question. found is false for what a table does not have.
func (v *view) ask(table, key string) (answer string, found bool, err error) {
	switch table {
	case TableDomains:
		return "OK", v.receives(key), nil
	case TableBoxes:
		return "OK", v.box(key), nil
	case TableAddresses:
		to := v.leads(key)
		return strings.Join(to, ","), len(to) > 0, nil
	case TableAwaited:
		// Postfix asks for the address, its domain, and more that nobody has.
		_, domain, ok := split(key)
		if !ok {
			domain = key
		}
		return "451 4.3.0 The mail of this domain is on its way here: please come again", v.awaits(domain), nil
	case TableForwarded:
		return ForwardedTo, v.resend(key) != "", nil
	case TableSenders:
		to := v.resend(key)
		return to, to != "", nil
	}
	return "", false, fmt.Errorf("there is no table %q", table)
}

// serveTables answers Postfix until the listener is closed.
func serveTables(ln net.Listener, known *store, log *slog.Logger) error {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			log.Warn("Postfix's questions", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			defer func() { _ = c.Close() }()
			if err := answerTables(c, known, log); !errors.Is(err, io.EOF) {
				log.Debug("a question ended", "error", err)
			}
		}()
	}
}

// answerTables answers one of Postfix's programs until it goes, or says what it
// did not understand.
func answerTables(c io.ReadWriter, known *store, log *slog.Logger) error {
	in := bufio.NewReader(c)
	for {
		q, err := readNetstring(in)
		if err != nil {
			return err
		}
		table, key, _ := strings.Cut(q, " ")
		reply := "NOTFOUND "
		v, err := known.now()
		if err == nil {
			var answer string
			var found bool
			if answer, found, err = v.ask(table, key); found {
				reply = "OK " + answer
			}
		}
		if err != nil {
			log.Error("cannot answer Postfix", "table", table, "error", err)
			reply = "TEMP Innkeeper cannot say"
		}
		if _, err := fmt.Fprintf(c, "%d:%s,", len(reply), reply); err != nil {
			return err
		}
	}
}

func readNetstring(in *bufio.Reader) (string, error) {
	size, err := in.ReadString(':')
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(size[:len(size)-1])
	if err != nil || n < 0 || n > maxQuestion {
		return "", fmt.Errorf("%q is no length", size)
	}
	b := make([]byte, n+1)
	if _, err := io.ReadFull(in, b); err != nil {
		return "", err
	}
	if b[n] != ',' {
		return "", errors.New("a question does not end with a comma")
	}
	return string(b[:n]), nil
}
