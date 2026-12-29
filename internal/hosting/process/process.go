// SPDX-License-Identifier: AGPL-3.0-only

// Package process holds the rules of a project's processes: web apps,
// workers and scheduled jobs (ADR-0025). The control plane checks with it,
// and the agent reads its names.
package process

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Kind is the kind of a process's object in a server's desired state.
const Kind = "process"

// The kinds of process, as the desired state names them.
const (
	KindWeb       = "web"
	KindWorker    = "worker"
	KindScheduled = "scheduled"
)

const (
	// MaxPerProject is how many processes a project may have.
	MaxPerProject = 20
	// FirstPort and LastPort bound the ports that web apps get.
	FirstPort = 20000
	LastPort  = 29999
	// MinMemory is the smallest memory cap.
	MinMemory = 64 << 20
	// DefaultTimeLimit and MaxTimeLimit bound a scheduled job's run, in
	// seconds; MinTimeLimit is the shortest.
	DefaultTimeLimit = 3600
	MinTimeLimit     = 60
	MaxTimeLimit     = 86400
	// maxCommand is the longest command line, in bytes.
	maxCommand = 4096
	// maxHealthPath is the longest health-check path.
	maxHealthPath = 1024
	// MaxVariables is how many variables an environment may have, and
	// MaxValue the longest value, in bytes.
	MaxVariables = 100
	MaxValue     = 32 << 10
)

var (
	nameRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

// CheckName says why a process's name is not valid, or returns nil.
func CheckName(name string) error {
	if !nameRE.MatchString(name) || strings.HasSuffix(name, "-") {
		return errors.New("use 2 to 32 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen")
	}
	return nil
}

// CheckCommand says why a command line is not valid, or returns nil. what
// names it in the message, such as "the command".
func CheckCommand(what, cmd string) error {
	switch {
	case strings.TrimSpace(cmd) == "":
		return fmt.Errorf("enter %s", what)
	case len(cmd) > maxCommand:
		return fmt.Errorf("%s is longer than 4 KiB", what)
	case !utf8.ValidString(cmd) || strings.ContainsAny(cmd, "\x00\r\n"):
		return fmt.Errorf("%s must be one line of text", what)
	}
	return nil
}

// CleanFolder checks a working folder, given from the home, and returns it
// cleaned: "" for the home.
func CleanFolder(folder string) (string, error) {
	if strings.HasPrefix(folder, "/") || strings.ContainsRune(folder, 0) || !utf8.ValidString(folder) || len(folder) > 1024 {
		return "", errors.New("give the folder from the project's home, such as apps/api")
	}
	clean := path.Clean("/" + folder)[1:]
	if slices.Contains(strings.Split(folder, "/"), "..") {
		return "", errors.New("the folder must be in the project's home")
	}
	return clean, nil
}

// CheckHealthPath says why a health-check path is not valid, or returns
// nil. "" is valid: the port is checked instead.
func CheckHealthPath(p string) error {
	if p == "" {
		return nil
	}
	if !strings.HasPrefix(p, "/") || len(p) > maxHealthPath {
		return errors.New("a health-check path starts with /, such as /healthz")
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f || r > '~' {
			return errors.New("a health-check path has no spaces, and only plain ASCII characters")
		}
	}
	return nil
}

// reserved are the variables that Innkeeper sets itself.
var reserved = []string{"PORT", "HOST", "PATH", "HOME", "USER", "LOGNAME", "SHELL", "PWD", "TERM", "LANG"}

// CheckVariable says why an environment variable is not valid, or returns
// nil.
func CheckVariable(name, value string) error {
	if !envNameRE.MatchString(name) {
		return errors.New("a name has letters, digits and underscores, and does not start with a digit")
	}
	if slices.Contains(reserved, name) || strings.HasPrefix(name, "INNKEEPER_") {
		return fmt.Errorf("%s is set by the server itself", name)
	}
	if len(value) > MaxValue {
		return errors.New("a value is at most 32 KiB")
	}
	if strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		return errors.New("a value must be text, without NUL characters")
	}
	return nil
}

// Runtime is a runtime a process may use, such as Node.js 22.
type Runtime struct {
	// Kind is "none", "node", "python" or "php".
	Kind    string
	Version string
}

// Name is how the desired state names it, such as "node-22"; "" for none.
func (r Runtime) Name() string {
	if r.Kind == "none" || r.Kind == "" {
		return ""
	}
	return r.Kind + "-" + r.Version
}

// NodeVersions are Node.js's supported LTS lines, newest first, which the
// agent installs from Node.js's official builds (ADR-0025, decision 5).
var NodeVersions = []string{"26", "24", "22"}

// PythonVersions are the distributions' Python that the agent installs.
var PythonVersions = []string{"3.12"}

// CheckRuntime says why a runtime cannot be used, or returns nil. php are
// the PHP versions that PHP sites may use.
func CheckRuntime(r Runtime, php []string) error {
	var versions []string
	switch r.Kind {
	case "none":
		if r.Version != "" {
			return errors.New("a command without a runtime has no version")
		}
		return nil
	case "node":
		versions = NodeVersions
	case "python":
		versions = PythonVersions
	case "php":
		versions = php
	default:
		return errors.New("choose a runtime: Node.js, Python, PHP or none")
	}
	if !slices.Contains(versions, r.Version) {
		return fmt.Errorf("%s %s is not offered: choose one of %s", r.Kind, r.Version, strings.Join(versions, ", "))
	}
	return nil
}
