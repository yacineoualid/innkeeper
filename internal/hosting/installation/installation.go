// SPDX-License-Identifier: AGPL-3.0-only

// Package installation holds the rules for installing an app of the
// catalogue into a new site (ADR-0027, decision 5). The control plane checks
// with it what people enter, and the agent checks again what it gets.
package installation

import (
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is the kind of an installation's object in a server's desired state.
const Kind = "app_installation"

// The installers that a catalogue's manifest may name.
const (
	WordPress = "wordpress"
	Laravel   = "laravel"
)

// What Laravel's own processes run, in the app's folder (ADR-0027, decision
// 9). A worker ends after an hour and starts again, so that it uses new code.
const (
	LaravelQueueWorker = "php artisan queue:work --tries=3 --max-time=3600"
	LaravelScheduler   = "php artisan schedule:run"
)

const (
	maxTitle = 200
	// maxEmail is WordPress's column for it.
	maxEmail = 100
)

var (
	languageRE = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]{1,12})?$`)
	// A user name goes on command lines and into addresses: letters and
	// digits, and no more than one mark in a row between them.
	userRE = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
)

// CheckTitle says what is wrong with a site's title.
func CheckTitle(s string) error {
	switch {
	case strings.TrimSpace(s) == "":
		return errors.New("enter a title for the site")
	case !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxTitle:
		return errors.New("use at most 200 characters for the title")
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return errors.New("the title has a character that cannot be shown")
	}
	return nil
}

// CheckLanguage says what is wrong with the form of a language, such as
// fr_FR. Whether WordPress has it is for its own server to say.
func CheckLanguage(s string) error {
	if !languageRE.MatchString(s) {
		return errors.New("choose a language of the list")
	}
	return nil
}

// CheckAdminUser says what is wrong with the administrator's user name.
func CheckAdminUser(s string) error {
	if len(s) < 3 || len(s) > 60 || !userRE.MatchString(s) {
		return errors.New("use 3 to 60 lowercase letters and digits, with single dots, hyphens or underscores between them")
	}
	return nil
}

// CheckAdminEmail says what is wrong with the administrator's address.
func CheckAdminEmail(s string) error {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s || len(s) > maxEmail || strings.ContainsAny(s, " \t\r\n\"'<>\\") {
		return errors.New("enter an e-mail address, such as ada@example.com")
	}
	return nil
}
