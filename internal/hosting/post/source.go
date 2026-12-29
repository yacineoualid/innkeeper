// SPDX-License-Identifier: AGPL-3.0-only

package post

import (
	"errors"
	"fmt"
	"strings"
)

// The ports of IMAP: encrypted from the first byte on, and with STARTTLS.
const (
	PortTLS      = 993
	PortSTARTTLS = 143
)

// microsoft are the ends of the names of Microsoft's mail servers. They take no
// passwords over IMAP any more.
var microsoft = []string{".office365.com", ".outlook.com", ".office.com", ".hotmail.com"}

// CheckSource reports why mail cannot be fetched from a mailbox on another server.
func CheckSource(host string, port uint32, user, password string) error {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	switch {
	case port != PortTLS && port != PortSTARTTLS:
		return fmt.Errorf("the port has to be %d, or %d with STARTTLS", PortTLS, PortSTARTTLS)
	case name == "" || len(name) > 253 || strings.ContainsAny(name, "/:@%\"\\ ") || !printable(name):
		return errors.New("the server's name is not valid")
	case user == "" || len(user) > 320 || !printable(user):
		return errors.New("the user name is not valid")
	case password == "" || len(password) > 1024 || !printable(password):
		return errors.New("the password is not valid")
	}
	for _, m := range microsoft {
		if strings.HasSuffix("."+name, m) {
			return errors.New("Microsoft takes no passwords over IMAP any more, so nothing can be fetched from there this way") //nolint:staticcheck // a name
		}
	}
	return nil
}

func printable(s string) bool {
	return strings.ToValidUTF8(s, "") == s && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}
