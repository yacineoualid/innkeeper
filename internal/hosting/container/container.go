// SPDX-License-Identifier: AGPL-3.0-only

// Package container holds the rules of a project's container apps: Compose
// files whose services its server runs with rootless Podman (ADR-0026).
// Package compose reads the files; this one is for the agent too, which
// never reads one.
package container

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is the kind of a container app's object in a server's desired state.
const Kind = "container_app"

const (
	// MaxPerProject is how many container apps a project may have.
	MaxPerProject = 10
	// MaxServices is how many services an app may have, and MaxPorts how
	// many ports they may have together.
	MaxServices = 20
	MaxPorts    = 40
	// MaxFile is the longest Compose file, in bytes.
	MaxFile = 256 << 10
	// MaxVariables is how many variables an app may have, and MaxValue the
	// longest value, in bytes.
	MaxVariables = 100
	MaxValue     = 32 << 10
	// MaxLogins is how many registry logins a project may have.
	MaxLogins = 20
	// LastNetwork is the highest number of an app's network in its project;
	// the first is 1. A project has more numbers than apps, as a removed
	// app's stays taken until its server confirms the removal.
	LastNetwork = 250
)

// Accounts' ranges of subordinate user and group IDs, for the users of
// their containers (ADR-0026, decision 4).
const (
	firstID = 1_000_000_000
	// IDCount is how many IDs a range has.
	IDCount = 65536
	// IDRanges is how many ranges a server has: they end below 2^31.
	IDRanges = 17500
)

// IDBase returns the first ID of a server's nth range, from 0.
func IDBase(n int32) uint32 { return uint32(firstID + int64(n)*IDCount) } //nolint:gosec // below 2^31 for n below IDRanges

// Docker is how a login names Docker Hub.
const Docker = "docker.io"

var (
	variableRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	hostRE     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// CheckVariable says why a variable of an app is not valid, or returns nil.
func CheckVariable(name, value string, secret bool) error {
	switch {
	case !variableRE.MatchString(name):
		return errors.New("a variable's name has letters, digits and underscores, and does not start with a digit")
	case len(value) > MaxValue:
		return fmt.Errorf("%s: a value is at most 32 KiB", name)
	case strings.ContainsRune(value, 0) || !utf8.ValidString(value):
		return fmt.Errorf("%s: a value must be text, without NUL characters", name)
	case secret && value == "":
		return fmt.Errorf("%s: a secret needs a value", name)
	}
	return nil
}

// CleanRegistry checks a registry's name, such as ghcr.io or
// registry.example.com:5000, and returns it as images name it.
func CleanRegistry(server string) (string, error) {
	invalid := errors.New("give the registry's name, such as ghcr.io or registry.example.com:5000")
	s := strings.ToLower(strings.TrimSpace(server))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "https://"), "/")
	switch s {
	case Docker, "index.docker.io", "index.docker.io/v1", "registry-1.docker.io", "hub.docker.com":
		return Docker, nil
	}
	host, port, hasPort := strings.Cut(s, ":")
	if hasPort {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return "", invalid
		}
	}
	if len(host) > 253 || !hostRE.MatchString(host) {
		return "", invalid
	}
	// A name without a dot is a folder of Docker Hub's in an image's name.
	if _, err := netip.ParseAddr(host); err != nil && !strings.Contains(host, ".") {
		return "", invalid
	}
	return s, nil
}

// CheckLogin says why a registry's user name or password is not valid, or
// returns nil.
func CheckLogin(username, password string) error {
	control := func(s string) bool { return !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) }
	switch {
	case username == "" || len(username) > 256 || control(username) || strings.Contains(username, ":"):
		return errors.New("a user name is 1 to 256 characters, without a colon")
	case password == "":
		return errors.New("enter a password or an access token")
	case len(password) > 4096 || control(password):
		return errors.New("a password is one line of text, of at most 4 KiB")
	}
	return nil
}
