// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"errors"
	"fmt"
	"strings"
)

// What the agent says when a switch does not go on. The sentences are here and not where they are used, as the control
// plane has to know them for the report without names (package said), and does not have the agent's code.
var (
	ErrPauseEnded = errors.New("the pause on the old server had ended, so visitors may have changed something there since")
	ErrTooLong    = errors.New("it took too long, and was ended")
	ErrNoKey      = errors.New("nobody has compared the old server's key")
)

// ClosedThere is about an account that is suspended.
const ClosedThere = "The account is suspended on the old server, so whoever still comes there reads that, and is not led here."

// VisitorsWait says that the old server does not lead visitors on, and why.
func VisitorsWait(why string) string {
	return "Visitors are not led on, and still see that the site is moving: " + why
}

// MailStays says that the old server does not lead mail on, and why.
func MailStays(why string) string { return "Mail is not led on: " + why }

// NoCertificate says which sites have no certificate on the new server yet.
func NoCertificate(hosts []string) string {
	return "There is no certificate here yet for " + strings.Join(hosts, ", ") + ". Until it comes, whoever asks for that with https:// by way of the old server sees an error."
}

// SilentHere says that a site does not answer on the new server.
func SilentHere(host string, err error) error {
	return fmt.Errorf("%s does not answer on this server: %w", host, err)
}

// WrongHere says that a site has an error on the new server.
func WrongHere(host string, status int) error {
	return fmt.Errorf("%s has an error on this server: it answers with %d", host, status)
}

// NothingHere says that the new server's web server does not answer at all.
func NothingHere(err error) error {
	return fmt.Errorf("this server's web server does not answer: %w", err)
}

// SilentThere says that a site does not answer on the old server.
func SilentThere(host string, err error) error {
	return fmt.Errorf("%s does not answer on the old server: %w", host, err)
}

// NotPaused says that the old server still shows a site.
func NotPaused(host string) error {
	return fmt.Errorf("the old server does not pause %s: visitors still get its pages", host)
}

// NotLed says that visitors of a site do not get to the new server by way of the old one.
func NotLed(host string) error {
	return fmt.Errorf("the old server does not lead visitors of %s to this one", host)
}
