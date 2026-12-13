// SPDX-License-Identifier: AGPL-3.0-only

// Package install_test checks the installer's arguments and preflight
// checks (ADR-0014) against a fake system: files under a test root and fake
// commands first on PATH. Installing itself needs systemd and root, so it is
// checked on the test servers.
package install_test

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// system is a fake server: files under the root (a name ending in "/" is a
// directory) and the bodies of fake commands.
type system struct {
	files    map[string]string
	commands map[string]string
}

// healthy returns a server that passes every check.
func healthy() system {
	return system{
		files: map[string]string{
			"etc/os-release":                   "ID=ubuntu\nVERSION_ID=\"24.04\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n",
			"proc/meminfo":                     "MemTotal:        8000000 kB\nMemFree:         7000000 kB\n",
			"sys/fs/cgroup/cgroup.controllers": "cpu io memory pids\n",
			"run/systemd/system/":              "",
			"home/":                            "",
		},
		commands: map[string]string{
			"id":          "echo 0",
			"uname":       "echo x86_64",
			"df":          dfOutput(104857600, 94371840),
			"findmnt":     "echo ext4",
			"ss":          "exit 0",
			"hostname":    "echo host1.example.com",
			"timedatectl": "echo yes",
			"ip":          "echo '2: eth0    inet 93.184.216.34/24 brd 93.184.216.255 scope global eth0'",
			"timeout":     "exit 0",
		},
	}
}

// dfOutput fakes df for a file system of size KiB with avail KiB free.
func dfOutput(size, avail int) string {
	return "printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\\n" +
		"/dev/sda1 " + strconv.Itoa(size) + " 1 " + strconv.Itoa(avail) + " 10%% /\\n'"
}

// listening fakes ss with a program on each of the given ports.
func listening(programs map[string]string) string {
	var b strings.Builder
	b.WriteString("case \"$*\" in\n")
	for port, program := range programs {
		b.WriteString("*:" + port + ") echo 'LISTEN 0 4096 *:" + port + " *:* users:((\"" + program + "\",pid=1,fd=3))' ;;\n")
	}
	b.WriteString("esac\n")
	return b.String()
}

func (s system) with(files, commands map[string]string) system {
	out := system{files: maps.Clone(s.files), commands: maps.Clone(s.commands)}
	for k, v := range files {
		if v == "-" {
			delete(out.files, k)
		} else {
			out.files[k] = v
		}
	}
	maps.Copy(out.commands, commands)
	return out
}

// run runs install.sh with args on the fake system and returns its exit code
// and output.
func run(t *testing.T, s system, stdin string, args ...string) (int, string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	root, bin := t.TempDir(), t.TempDir()
	for name, content := range s.files {
		p := filepath.Join(root, name)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range s.commands {
		script := "#!/bin/sh\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil { //nolint:gosec // a fake command must be executable
			t.Fatal(err)
		}
	}

	cmd := exec.Command(bash, append([]string{"install.sh"}, args...)...) //nolint:gosec // the test's own script
	cmd.Env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"HOME=" + t.TempDir(),
		"LC_ALL=C",
		"INNKEEPER_INSTALL_TEST_ROOT=" + root,
	}
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, string(out)
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out)
	default:
		t.Fatal(err)
		return 0, ""
	}
}

const token = "ikjoin_eyJ2IjoxfQ"

func TestChecks(t *testing.T) {
	tlsFile := filepath.Join(t.TempDir(), "panel.pem")
	if err := os.WriteFile(tlsFile, []byte("not checked here"), 0o600); err != nil {
		t.Fatal(err)
	}
	joined := func(address string) map[string]string {
		return map[string]string{"var/lib/innkeeper/agent/node.json": "{\n  \"node_id\": \"0193\",\n  \"address\": \"" + address + "\"\n}"}
	}

	for _, tt := range []struct {
		name  string
		sys   system
		args  []string
		stdin string
		code  int
		want  []string
		not   []string
	}{
		{
			name: "healthy main server",
			sys:  healthy(),
			want: []string{
				"pass  Running as root", "pass  Ubuntu 24.04.1 LTS", "pass  Processor x86_64",
				"pass  systemd is running", "pass  cgroup v2", "pass  7.6 GiB of memory",
				"pass  90.0 GiB free on /", "pass  /home is on ext4", "pass  No other control panel",
				"pass  Port 8443 is free", "pass  Port 8444 is free", "pass  Host name host1.example.com",
				"pass  The clock is synchronised", "pass  Public address 93.184.216.34",
				"pass  Outbound port 25 is open", "0 failure(s), 0 warning(s).",
			},
			not: []string{"  warn  ", "  FAIL  "},
		},
		{
			name: "AlmaLinux on arm64",
			sys: healthy().with(
				map[string]string{"etc/os-release": "ID=\"almalinux\"\nVERSION_ID=\"9.5\"\nPRETTY_NAME=\"AlmaLinux 9.5 (Teal Serval)\"\n"},
				map[string]string{"uname": "echo aarch64", "findmnt": "echo xfs"}),
			want: []string{"pass  AlmaLinux 9.5 (Teal Serval)", "pass  Processor aarch64", "pass  /home is on xfs"},
			not:  []string{"FAIL"},
		},
		{
			name: "failures",
			sys: healthy().with(
				map[string]string{
					"etc/os-release":                   "ID=centos\nVERSION_ID=\"7\"\nPRETTY_NAME=\"CentOS Linux 7 (Core)\"\n",
					"proc/meminfo":                     "MemTotal:        1000000 kB\n",
					"run/systemd/system/":              "-",
					"sys/fs/cgroup/cgroup.controllers": "-",
					"usr/local/cpanel/":                "",
					"etc/webmin/":                      "",
				},
				map[string]string{
					"id":    "echo 1000",
					"uname": "echo i686",
					"df":    dfOutput(20971520, 5242880),
					"ss":    listening(map[string]string{"8443": "nginx"}),
				}),
			code: 1,
			want: []string{
				"FAIL  Not running as root.", "Run it with sudo",
				"FAIL  CentOS Linux 7 (Core) is not supported.", "add --unsupported-os",
				"FAIL  The i686 processor is not supported.",
				"FAIL  systemd is not running.", "FAIL  The server does not use cgroup v2.",
				"FAIL  1.0 GiB of memory: Innkeeper needs at least 2 GB.",
				"FAIL  5.0 GiB free on /: Innkeeper needs at least 10 GB.",
				"FAIL  cPanel is installed (/usr/local/cpanel).", "FAIL  Webmin is installed (/etc/webmin).",
				"FAIL  Port 8443 is in use by nginx.", "pass  Port 8444 is free",
				"10 failure(s)",
			},
		},
		{
			name: "warnings",
			sys: healthy().with(
				map[string]string{"proc/meminfo": "MemTotal:        3000000 kB\n"},
				map[string]string{
					"df":          dfOutput(31457280, 26214400),
					"findmnt":     "echo btrfs",
					"hostname":    "echo vps1",
					"timedatectl": "echo no",
					"ip":          "printf '2: eth0    inet 10.0.0.5/24 scope global eth0\\n3: eth1    inet 100.64.1.2/10 scope global eth1\\n'",
					"timeout":     "exit 1",
					"ss":          listening(map[string]string{"80": "apache2"}),
				}),
			want: []string{
				"warn  2.9 GiB of memory: 4 GB or more is recommended.",
				"warn  The disk holding /home has 30.0 GiB: 40 GB or more is recommended for hosting.",
				"warn  /home is on btrfs.", "need ext4 or XFS",
				"warn  The host name vps1 is not a fully qualified domain name.",
				"warn  The clock is not synchronised.",
				"warn  No public IPv4 address: this server seems to be behind NAT.",
				"warn  Outbound port 25 seems blocked.",
				"warn  Port 80 is in use by apache2.",
				"0 failure(s), 8 warning(s).",
			},
		},
		{
			name: "a server sold with 2 GB passes",
			sys:  healthy().with(map[string]string{"proc/meminfo": "MemTotal:        1940000 kB\n"}, nil),
			want: []string{"warn  1.9 GiB of memory: 4 GB or more is recommended."},
			not:  []string{"FAIL"},
		},
		{
			name: "unsupported operating system",
			sys:  healthy().with(map[string]string{"etc/os-release": "ID=debian\nVERSION_ID=\"12\"\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n"}, nil),
			code: 1,
			want: []string{"FAIL  Debian GNU/Linux 12 (bookworm) is not supported."},
		},
		{
			name: "unsupported operating system, on request",
			sys:  healthy().with(map[string]string{"etc/os-release": "ID=debian\nVERSION_ID=\"12\"\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n"}, nil),
			args: []string{"--unsupported-os"},
			want: []string{"warn  Debian GNU/Linux 12 (bookworm) is not supported; going on because of --unsupported-os."},
			not:  []string{"FAIL"},
		},
		{
			name: "no package manager",
			sys:  healthy().with(map[string]string{"etc/os-release": "ID=alpine\nVERSION_ID=3.21.0\nPRETTY_NAME=\"Alpine Linux v3.21\"\n"}, nil),
			args: []string{"--unsupported-os"},
			code: 1,
			want: []string{"FAIL  Alpine Linux v3.21 has neither apt nor dnf"},
		},
		{
			name: "upgrade of the main server",
			sys: healthy().with(joined("127.0.0.1:8444"),
				map[string]string{"ss": listening(map[string]string{"8443": "innkeeper-core", "8444": "innkeeper-core"})}),
			want: []string{"pass  Port 8443 is used by Innkeeper", "pass  Port 8444 is used by Innkeeper"},
			not:  []string{"FAIL", "only its agent"},
		},
		{
			name: "upgrade of a secondary server",
			sys: healthy().with(joined("panel.example.com:8444"),
				map[string]string{"ss": listening(map[string]string{"8443": "nginx"})}),
			want: []string{"pass  This server joined the installation at panel.example.com:8444: only its agent is upgraded"},
			not:  []string{"FAIL", "Port 8443"},
		},
		{
			name: "a main server whose agent joined through its public name",
			sys: healthy().with(map[string]string{
				"var/lib/innkeeper/agent/node.json":                                 `{"node_id": "0193", "address": "panel.example.com:8444"}`,
				"etc/systemd/system/multi-user.target.wants/innkeeper-core.service": "[Unit]\n",
			}, nil),
			want: []string{"pass  Port 8443 is free"},
			not:  []string{"only its agent"},
		},
		{
			// After --join, the control plane is installed but disabled.
			name: "a secondary server that was a main server before",
			sys: healthy().with(map[string]string{
				"var/lib/innkeeper/agent/node.json":             `{"node_id": "0193", "address": "panel.example.com:8444"}`,
				"usr/lib/systemd/system/innkeeper-core.service": "[Unit]\n",
			}, nil),
			want: []string{"only its agent is upgraded"},
			not:  []string{"Port 8443"},
		},
		{
			name: "joining needs no control plane ports",
			sys:  healthy().with(nil, map[string]string{"ss": listening(map[string]string{"8443": "nginx", "8444": "nginx"})}),
			args: []string{"--join", token},
			not:  []string{"FAIL", "Port 8443", "Port 8444"},
		},
		{
			name:  "joining with the token on standard input",
			sys:   healthy(),
			args:  []string{"--join", "-"},
			stdin: "  ikjoin_eyJ2IjoxfQ \n",
			not:   []string{"FAIL"},
		},
		{
			name: "joining from this server's own control plane",
			sys:  healthy().with(joined("127.0.0.1:8444"), nil),
			args: []string{"--join", token},
			want: []string{"pass  The agent leaves this server's own control plane to join the new installation"},
		},
		{
			name: "joining a server that joined elsewhere",
			sys:  healthy().with(joined("old.example.com:8444"), nil),
			args: []string{"--join", token},
			code: 1,
			want: []string{"FAIL  This server has already joined the installation at old.example.com:8444.", "--join TOKEN --force"},
		},
		{
			name: "moving a server on request",
			sys:  healthy().with(joined("old.example.com:8444"), nil),
			args: []string{"--join", token, "--force"},
			want: []string{"warn  This server leaves the installation at old.example.com:8444 because of --force."},
			not:  []string{"FAIL"},
		},
		{
			name: "the panel's port follows the public URL",
			sys:  healthy().with(nil, map[string]string{"ss": listening(map[string]string{"8443": "nginx"})}),
			args: []string{"--public-url=https://panel.example.com:9443", "--tls-cert", tlsFile, "--tls-key", tlsFile},
			want: []string{"pass  Port 9443 is free", "pass  Port 8444 is free"},
			not:  []string{"FAIL", "Port 8443"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, out := run(t, tt.sys, tt.stdin, append([]string{"--check"}, tt.args...)...)
			if code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			for _, w := range tt.want {
				if !strings.Contains(out, w) {
					t.Errorf("output lacks %q", w)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(out, n) {
					t.Errorf("output has %q", n)
				}
			}
			if t.Failed() {
				t.Log(out)
			}
		})
	}
}

func TestArguments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--bogus"}, "unknown option --bogus"},
		{[]string{"--join"}, "--join needs a value"},
		{[]string{"--join="}, "--join needs a value"},
		{[]string{"--join", "abc"}, "this is not a join token"},
		{[]string{"--join", token, "--config", file}, "--config is for the main server"},
		{[]string{"--join", token, "--public-url", "https://panel.example.com:8443"}, "--public-url is for the main server"},
		{[]string{"--force"}, "--force goes with --join"},
		{[]string{"--tls-cert", file}, "--tls-cert and --tls-key go together"},
		{[]string{"--tls-cert", file, "--tls-key", file}, "--tls-cert needs --public-url"},
		{[]string{"--public-url", "https://panel.example.com", "--tls-cert", file, "--tls-key", file}, "https://panel.example.com:8443"},
		{[]string{"--public-url", "https://panel.example.com:8444", "--tls-cert", file, "--tls-key", file}, "port 8444 is the agents' port"},
		{[]string{"--public-url", "https://panel.example.com:8443", "--tls-cert", file, "--tls-key", "/nonexistent"}, "--tls-key: cannot read /nonexistent"},
		{[]string{"--public-url", "http://panel.example.com"}, "plain http works only on localhost"},
		{[]string{"--public-url", "panel.example.com"}, "is not a URL"},
		{[]string{"--agent-address", "panel.example.com"}, "is not host:port"},
		{[]string{"--s3-secret-file", file}, "--s3-secret-file goes with --config"},
		{[]string{"--config", "/nonexistent"}, "--config: cannot read /nonexistent"},
		{[]string{"--version", "latest"}, "is not a version"},
		{[]string{"--from", "/nonexistent"}, "is not a directory"},
		{[]string{"--from", t.TempDir(), "--version", "v0.1.0"}, "leave it out with --from"},
	} {
		code, out := run(t, healthy(), "", append([]string{"--check"}, tt.args...)...)
		if code != 2 || !strings.Contains(out, tt.want) {
			t.Errorf("install.sh %q = %d %q, want 2 and %q", tt.args, code, out, tt.want)
		}
	}

	code, out := run(t, healthy(), "", "--help")
	if code != 0 || !strings.Contains(out, "sudo bash install.sh --join TOKEN") {
		t.Errorf("--help = %d %q", code, out)
	}
	// Plain http is fine on localhost, for an SSH tunnel.
	if code, out := run(t, healthy(), "", "--check", "--public-url", "http://localhost:8443/"); code != 0 {
		t.Errorf("--public-url http://localhost:8443/ = %d %q", code, out)
	}
}
