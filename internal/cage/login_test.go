// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"slices"
	"testing"
)

func TestAsLoginShell(t *testing.T) {
	env := func(vars map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
	}
	none := env(nil)
	sftp := SFTPServer()
	for _, tc := range []struct {
		name  string
		argv0 string
		args  []string
		env   func(string) (string, bool)
		tty   bool
		want  Invocation
		ok    bool
	}{
		{"a login", "-ik-cage", nil, none, true, Invocation{Interactive: true}, true},
		{"a login by path", "/usr/libexec/innkeeper/-ik-cage", nil, none, false, Invocation{Interactive: true}, true},
		{"su -c", "ik-cage", []string{"-c", "id"}, none, false, Invocation{ShellCommand: "id"}, true},
		{"ssh, a shell on a terminal", "ik-cage", []string{"-c", SSHCommand}, none, true, Invocation{Interactive: true}, true},
		{"ssh -T, a shell without a terminal", "ik-cage", []string{"-c", SSHCommand}, none, false, Invocation{}, true},
		{"ssh, an empty command", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": " "}), true, Invocation{Interactive: true}, true},
		{"ssh, a command", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "ls -la"}), false, Invocation{ShellCommand: "ls -la"}, true},
		{"ssh -t, a command on a terminal", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "top"}), true, Invocation{ShellCommand: "top", Interactive: true}, true},
		// sshd hands SFTP over with a trailing space (ADR-0024's lab), and
		// with the Subsystem line's options.
		{"ssh, internal-sftp", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "internal-sftp "}), false, Invocation{Cmd: []string{sftp}}, true},
		{"ssh, sftp-server", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "/usr/libexec/openssh/sftp-server -l INFO"}), false, Invocation{Cmd: []string{sftp}}, true},
		{"ssh, sftp on a terminal", "ik-cage", []string{"-c", SSHCommand}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "internal-sftp"}), true, Invocation{Cmd: []string{sftp}}, true},
		// Without the forced command, the client's text is a command like
		// any other: it never names the program that runs.
		{"-c with SSH_ORIGINAL_COMMAND but no forced command", "ik-cage", []string{"-c", "id"}, env(map[string]string{"SSH_ORIGINAL_COMMAND": "internal-sftp"}), false, Invocation{ShellCommand: "id"}, true},
		{"the cage's own flags", "ik-cage", []string{"-interactive", "--", "id"}, none, true, Invocation{}, false},
		{"no arguments", "ik-cage", nil, none, true, Invocation{}, false},
	} {
		got, ok := AsLoginShell(tc.argv0, tc.args, tc.env, tc.tty)
		if ok != tc.ok || got.ShellCommand != tc.want.ShellCommand || got.Interactive != tc.want.Interactive || !slices.Equal(got.Cmd, tc.want.Cmd) {
			t.Errorf("%s: got %+v, %v; want %+v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestIsSFTP(t *testing.T) {
	for cmd, want := range map[string]bool{
		"internal-sftp":                                true,
		"/usr/lib/openssh/sftp-server":                 true,
		"/usr/libexec/openssh/sftp-server -f AUTHPRIV": true,
		"sftp-server":                                  true,
		"ls":                                           false,
		"internal-sftpx":                               false,
		"echo internal-sftp":                           false,
	} {
		if got := isSFTP(cmd); got != want {
			t.Errorf("isSFTP(%q) = %v", cmd, got)
		}
	}
}
