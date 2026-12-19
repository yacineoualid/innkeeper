// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"os"
	"path"
	"strings"
)

// Path is where the agent's package installs ik-cage, every account's login
// shell (ADR-0024). It is in /usr/libexec, whose programs SELinux lets a
// login or a service start (ADR-0005, decision 4); Ubuntu's AppArmor
// profile for the cage names it.
const Path = "/usr/libexec/innkeeper/ik-cage"

// SSHCommand is the forced command of the sshd drop-in for accounts. sshd
// runs it with the account's login shell, ik-cage, which then reads what
// the client asked for from SSH_ORIGINAL_COMMAND.
const SSHCommand = Path + " -ssh"

// Shell is the shell inside the cage: never the login shell, which is the
// cage itself.
const Shell = "/bin/bash"

// sftpServers are OpenSSH's SFTP server on Ubuntu and on AlmaLinux.
var sftpServers = []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server"}

// Invocation is what ik-cage was started to run.
type Invocation struct {
	// Cmd runs as it is; empty for the account's shell as a login shell.
	Cmd []string
	// ShellCommand, if set, is run by the account's shell with -c.
	ShellCommand string
	// Interactive keeps the terminal session, as for Options.
	Interactive bool
}

// AsLoginShell reads how a login program started ik-cage as an account's
// login shell: "-ik-cage" for a login, and "-c COMMAND" for a command, as
// sshd and su run a shell. sshd's forced command (SSHCommand) hands over
// what the client asked for in SSH_ORIGINAL_COMMAND: nothing for a shell,
// SFTP (internal-sftp or a sftp-server), or a command. tty says whether
// standard input is a terminal, which a session keeps. ok is false when
// ik-cage was started otherwise, with its own flags.
func AsLoginShell(argv0 string, args []string, lookupEnv func(string) (string, bool), tty bool) (inv Invocation, ok bool) {
	if strings.HasPrefix(path.Base(argv0), "-") {
		return Invocation{Interactive: true}, true
	}
	if len(args) != 2 || args[0] != "-c" {
		return Invocation{}, false
	}
	command := args[1]
	if command == SSHCommand {
		original, set := lookupEnv("SSH_ORIGINAL_COMMAND")
		command = strings.TrimSpace(original)
		if !set || command == "" {
			return Invocation{Interactive: tty}, true
		}
		if isSFTP(command) {
			return Invocation{Cmd: []string{SFTPServer()}}, true
		}
	}
	return Invocation{ShellCommand: command, Interactive: tty}, true
}

// isSFTP reports whether a session's command asks for SFTP: OpenSSH's
// internal-sftp, or a sftp-server, with whatever options sshd's Subsystem
// line gives it. The cage runs its own sftp-server in either case.
func isSFTP(command string) bool {
	f := strings.Fields(command)
	return len(f) > 0 && (f[0] == "internal-sftp" || path.Base(f[0]) == "sftp-server")
}

// SFTPServer returns OpenSSH's sftp-server on this system, or Ubuntu's path
// if neither is installed, which then fails in the cage with a message.
func SFTPServer() string {
	for _, p := range sftpServers {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return sftpServers[0]
}
