// SPDX-License-Identifier: AGPL-3.0-only

// Package ftp has the rules for FTP accounts that the control plane and the agent share
// (ADR-0062): their logins, folders and passwords, and the ports of a server.
package ftp

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ServerKind is the kind of the object that turns a server's FTP on. Its ID is the
// server's.
const ServerKind = "ftp_server"

const (
	// Port is for sign-ins, which are encrypted after AUTH TLS. PortTLS is encrypted from
	// the first byte on.
	Port    = 21
	PortTLS = 990
	// FirstDataPort and LastDataPort are for what is transferred. They are above those of
	// projects' apps, and below those that the kernel gives to connections. The last ten
	// are for sign-ins at PortTLS.
	FirstDataPort = 30000
	LastDataPort  = 30099

	// MaxAccounts is how many a project may have.
	MaxAccounts = 50
	// MaxSessions is how many of a project's can be signed in at once. Programs open
	// several.
	MaxSessions = 20

	maxFolder = 1000
	maxLogin  = 200
)

var (
	namePattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,30}[a-z0-9])?$`)
	loginPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._+-]*[A-Za-z0-9])?(@[a-z0-9]([a-z0-9.-]*[a-z0-9])?)?$`)
)

// CheckName returns the name of a new account, which is what comes before the "@".
func CheckName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !namePattern.MatchString(name) {
		return "", errors.New("use up to 32 letters, digits, dots, hyphens and underscores, such as designer")
	}
	return name, nil
}

// Login is what one signs in with to a new account.
func Login(name, project string) string { return name + "@" + project }

// CheckLogin reports why something cannot be a login.
func CheckLogin(login string) error {
	if len(login) > maxLogin || !loginPattern.MatchString(login) {
		return errors.New("the login is not valid")
	}
	return nil
}

// CheckFolder returns a folder of the home as a path in it, such as "sites/blog", and ""
// for the home itself.
func CheckFolder(folder string) (string, error) {
	folder = strings.TrimSpace(folder)
	if !utf8.ValidString(folder) || strings.ContainsFunc(folder, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", errors.New("the folder has characters that nobody can type")
	}
	if len(folder) > maxFolder {
		return "", fmt.Errorf("the folder has at most %d characters", maxFolder)
	}
	clean := strings.TrimPrefix(path.Clean("/"+folder), "/")
	for part := range strings.SplitSeq(strings.Trim(folder, "/"), "/") {
		if part == ".." {
			return "", errors.New("the folder has to be in the project's home")
		}
	}
	return clean, nil
}

// Task is what ik-ftp asks the agent when somebody signs in, and Answer what it hears.
// With an answer without a problem come two open files: where the project's sftp-server
// reads, and where it writes.
type Task struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	// Address is from where, such as 192.0.2.7.
	Address string `json:"address"`
}

// Answer is the agent's.
type Answer struct {
	// Problem is what to tell whoever signs in.
	Problem string `json:"problem,omitempty"`
	// Folder is the one that the account sees, as the sftp-server knows it, such as
	// /home/anna/sites/blog.
	Folder   string `json:"folder,omitempty"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

// News is what ik-ftp says afterwards, now and then: what somebody is doing.
type News struct {
	// Doing is such as "uploads", with the file, and how much of it went through. All are
	// empty while nothing happens.
	Doing string `json:"doing,omitempty"`
	File  string `json:"file,omitempty"`
	Bytes uint64 `json:"bytes,omitempty"`
}

// What somebody can be doing.
const (
	Uploads   = "uploads"
	Downloads = "downloads"
)

// Where the agent writes what ik-ftp needs, and where it listens for it.
const (
	Dir          = "/etc/innkeeper/ftp"
	SettingsFile = "settings.json"
	CertFile     = "cert.pem"
	KeyFile      = "key.pem"
	RunDir       = "/run/innkeeper-ftp"
	Socket       = "agent.sock"
	// User is whom ik-ftp runs as.
	User = "innkeeper-ftp"
)

// Settings are ik-ftp's.
type Settings struct {
	// Host is the server's name, and IPv4 the address that others know it by, if that is
	// not one of its own.
	Host string `json:"host"`
	IPv4 string `json:"ipv4,omitempty"`
}

// PatienceToSignIn is how long somebody may be connected without a password.
const PatienceToSignIn = time.Minute
