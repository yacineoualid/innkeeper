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
			name: "an upgrade on a disk that fills up",
			sys:  healthy().with(joined("127.0.0.1:8444"), map[string]string{"df": dfOutput(104857600, 5242880)}),
			want: []string{"warn  5.0 GiB free on /: 10 GB or more is recommended.", "0 failure(s)"},
		},
		{
			name: "an upgrade on a full disk",
			sys:  healthy().with(joined("127.0.0.1:8444"), map[string]string{"df": dfOutput(104857600, 524288)}),
			code: 1,
			want: []string{"FAIL  0.5 GiB free on /: an upgrade needs at least 1 GB.", "1 failure(s)"},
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
				}),
			want: []string{
				"warn  2.9 GiB of memory: 4 GB or more is recommended.",
				"warn  The disk holding /home has 30.0 GiB: 40 GB or more is recommended for hosting.",
				"warn  /home is on btrfs.", "need ext4 or XFS",
				"warn  The host name vps1 is not a fully qualified domain name.",
				"warn  The clock is not synchronised.",
				"warn  No public IPv4 address: this server seems to be behind NAT.",
				"warn  Outbound port 25 seems blocked.",
				"0 failure(s), 7 warning(s).",
			},
		},
		{
			name: "another web server on the main server",
			sys:  healthy().with(nil, map[string]string{"ss": listening(map[string]string{"80": "apache2"})}),
			code: 1,
			want: []string{"FAIL  Port 80 is in use by apache2.", "pass  Port 443 is free"},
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
			name: "upgrade of the main server, with its edge",
			sys: healthy().with(joined("127.0.0.1:8444"), map[string]string{"ss": listening(map[string]string{
				"8443": "innkeeper-core", "8444": "innkeeper-core", "80": "innkeeper-edge", "443": "innkeeper-edge",
			})}),
			want: []string{"pass  Port 80 is used by Innkeeper's edge", "pass  Port 443 is used by Innkeeper's edge"},
			not:  []string{"FAIL"},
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
			name: "a web server on a secondary server is only a warning",
			sys:  healthy().with(nil, map[string]string{"ss": listening(map[string]string{"80": "apache2"})}),
			args: []string{"--join", token},
			want: []string{"warn  Port 80 is in use by apache2."},
			not:  []string{"FAIL", "Port 443 is free"},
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
		{[]string{"--public-url", "https://panel.example.com", "--tls-cert", file, "--tls-key", file}, "or --domain panel.example.com for port 443"},
		{[]string{"--domain"}, "--domain needs a value"},
		{[]string{"--domain", "https://panel.example.com"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "panel.example.com:8443"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "panel"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "203.0.113.5"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "-x.example.com"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "a..example.com"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "x.example.com;id"}, "is not a name such as panel.example.com"},
		{[]string{"--domain", "panel.example.com", "--public-url", "https://panel.example.com"}, "--domain gets its certificate by itself"},
		{[]string{"--domain", "panel.example.com", "--tls-cert", file, "--tls-key", file}, "--domain gets its certificate by itself"},
		{[]string{"--domain", "panel.example.com", "--local"}, "--local is for a panel without an address"},
		{[]string{"--join", token, "--domain", "panel.example.com"}, "--domain is for the main server"},
		{[]string{"--join", token, "--local"}, "--local is for the main server"},
		{[]string{"--restore", file, "--local"}, "--local is not for --restore"},
		{[]string{"--public-url", "panel.example.com"}, "is not a URL"},
		{[]string{"--agent-address", "panel.example.com"}, "is not host:port"},
		{[]string{"--s3-secret-file", file}, "--s3-secret-file goes with --config"},
		{[]string{"--smtp-password-file", file}, "--smtp-password-file goes with --config"},
		{[]string{"--config", "/nonexistent"}, "--config: cannot read /nonexistent"},
		{[]string{"--version", "latest"}, "is not a version"},
		{[]string{"--restore", "/nonexistent"}, "--restore: cannot read /nonexistent"},
		{[]string{"--restore", file, "--join", token}, "--restore is for the main server"},
		{[]string{"--restore", file, "--public-url", "https://panel.example.com:8443"}, "--public-url is not for --restore"},
		{[]string{"--restore", file, "--config", file}, "--config is not for --restore"},
		{[]string{"--restore", file, "--smtp-password-file", file}, "--smtp-password-file goes with --config"},
		{[]string{"--restore", file, "--tls-key", file}, "--tls-cert and --tls-key go together"},
		{[]string{"--backups", "/mnt"}, "--backups goes with --restore"},
		{[]string{"--s3-access-key", "x"}, "--s3-access-key goes with --restore"},
		{[]string{"--yes"}, "--yes goes with --restore"},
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
	if code, out := run(t, healthy(), "", "--check", "--restore", file, "--s3-secret-file", file, "--s3-access-key", "x", "--backups", "/mnt", "--tls-cert", file, "--tls-key", file, "--yes"); code != 0 {
		t.Errorf("--restore with all that goes with it = %d %q", code, out)
	}
	for _, args := range [][]string{{"--local"}, {"--restore", file, "--domain", "localhost.localdomain"}} {
		s := healthy().with(nil, map[string]string{"getent": "echo '93.184.216.34 STREAM'"})
		if code, out := run(t, s, "", append([]string{"--check"}, args...)...); code != 0 {
			t.Errorf("%v = %d %q", args, code, out)
		}
	}
	// Plain http is fine on localhost, for an SSH tunnel.
	if code, out := run(t, healthy(), "", "--check", "--public-url", "http://localhost:8443/"); code != 0 {
		t.Errorf("--public-url http://localhost:8443/ = %d %q", code, out)
	}
}

// TestDomain checks where the panel's name leads before anything is installed.
func TestDomain(t *testing.T) {
	for name, tt := range map[string]struct {
		getent, ip string
		code       int
		want       string
	}{
		"nowhere": {"exit 2", "", 1, "FAIL  panel.example.com leads nowhere yet.\n        Add this record at your DNS provider, and run the installer again once it works:  panel.example.com  A  93.184.216.34\n"},
		"nowhere, behind NAT": {
			"exit 2", "echo '2: eth0    inet 10.0.0.5/24 brd 10.0.0.255 scope global eth0'", 1,
			"panel.example.com  A  with this server's public IPv4 address",
		},
		"here": {"echo '93.184.216.34 STREAM panel.example.com'; echo '93.184.216.34 DGRAM'", "", 0, "pass  panel.example.com leads to this server"},
		"here, and elsewhere over IPv6": {
			"echo '93.184.216.34 STREAM'; echo '2001:db8::9 STREAM'", "", 0,
			"warn  panel.example.com leads to 2001:db8::9, which this server does not have.",
		},
		"elsewhere": {"echo '93.184.216.99 STREAM'", "", 0, "warn  panel.example.com leads to 93.184.216.99, which this server does not have."},
	} {
		s := healthy().with(nil, map[string]string{"getent": `[ "$*" = "ahosts panel.example.com" ] || exit 9; ` + tt.getent})
		if tt.ip != "" {
			s = s.with(nil, map[string]string{"ip": tt.ip})
		}
		// Capitals and a final dot mean the same name.
		code, out := run(t, s, "", "--check", "--domain", "Panel.Example.com.")
		if code != tt.code || !strings.Contains(out, tt.want) {
			t.Errorf("%s: %d %q, want %d and %q", name, code, out, tt.code, tt.want)
		}
	}
}

// harness runs one of the installer's package checks (ADR-0015) in bash: it
// defines the helpers they use and loads verify_signature and check_sums from
// install.sh. PATH holds only the fake commands and the tools the checks use,
// so a cosign, ik-update or curl installed on the machine stays out. It returns
// the exit code, the output and the arguments the fake checker got.
func harness(t *testing.T, commands map[string]string, release string, call ...string) (int, string, string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	bin := t.TempDir()
	for _, tool := range []string{"head", "mktemp", "sed", "sha256sum"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range commands {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := `set -euo pipefail
REPO=yacineoualid/innkeeper
RELEASE_WORKFLOW="https://github.com/$REPO/.github/workflows/release.yml"
RELEASE_ISSUER=https://token.actions.githubusercontent.com
LOG_FILE=/dev/null
UPDATER=${ARGS%/*}/ik-update
release=$1
shift
temporary=()
say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*"; exit 1; }
eval "$(sed -n '/^verify_signature() {/,/^}/p; /^check_sums() {/,/^}/p' install.sh)"
"$@"
`
	cmd := exec.Command(bash, append([]string{"-c", script, "harness", release}, call...)...) //nolint:gosec // the test's own script
	cmd.Env = []string{"PATH=" + bin, "ARGS=" + filepath.Join(bin, "args")}
	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(bin, "args"))
	return code, string(out), string(args)
}

// TestStartsOnce: a package restarts its service, and the installer does so
// again only if that does not run or has new settings.
func TestStartsOnce(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	const script = `set -euo pipefail
LOG_FILE=/dev/null
eval "$(sed -n '/^\(start_core\|restart_core\|wait_core\|start_edge\|restart_edge\|wait_edge\|fresh\|began\)() {/,/^}/p' install.sh)"
AGENT_PORT=8444
step() { :; }
say() { :; }
open_ports() { :; }
run() { "$@"; }
ss() { echo listening; }
journalctl() { :; }
systemctl() {
	case $1 in
	show) echo "$NOW" ;;
	is-active) [[ $ACTIVE == yes || $done == *"$3"* ]] ;;
	restart) echo "restart $2"; done+=$2 ;;
	esac
}
done="" core_began=100 edge_began=100 settings_changed=$CHANGED
start_core
start_edge
`
	const both = "restart innkeeper-core.service\nrestart innkeeper-edge.service\n"
	for _, tt := range []struct{ name, now, active, changed, want string }{
		{"the packages have done it", "200", "yes", "false", ""},
		{"the same version again", "100", "yes", "false", both},
		{"another setting", "200", "yes", "true", both},
		{"they did not run", "200", "no", "false", both},
		{"a first installation", "0", "no", "false", both},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(bash, "-c", script)
			cmd.Env = append(os.Environ(), "NOW="+tt.now, "ACTIVE="+tt.active, "CHANGED="+tt.changed)
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != tt.want {
				t.Errorf("it said %q, want %q (%v)", out, tt.want, err)
			}
		})
	}
}

// TestAptWaits: a new server updates itself in its first minutes. The
// installer waits for that and says so; its log has what apt said.
func TestAptWaits(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	install := func(says string) (string, string, string) {
		t.Helper()
		_ = os.Remove(filepath.Join(dir, "calls"))
		for name, body := range map[string]string{"sleep": "", "apt-get": `echo "$LANG $LC_MESSAGES $*" >>"$DIR/calls"
[ "$(wc -l <"$DIR/calls")" -gt 2 ] || { echo "` + says + `"; exit 100; }
echo "All is there"`} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // a fake command must be executable
				t.Fatal(err)
			}
		}
		cmd := exec.Command(bash, "-c", `set -euo pipefail
LOG_FILE=$DIR/log
: >"$LOG_FILE"
say() { printf '%s\n' "$*"; }
eval "$(sed -n '/^run() {/,/^}/p; /^apt_run() {/,/^}/p; /^apt_updated=/,/^}/p' install.sh)"
run apt_get install curl`)
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "DIR=" + dir, "LC_ALL=C.UTF-8"}
		out, _ := cmd.CombinedOutput()
		log, _ := os.ReadFile(filepath.Join(dir, "log"))
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return string(out), string(log), string(calls)
	}
	out, log, calls := install("E: Could not get lock /var/lib/apt/lists/lock. It is held by process 7 (apt-get)")
	if out != "Another program installs packages, such as this server's own updates. Waiting for it, for ten minutes at most.\n" {
		t.Errorf("it says %q", out)
	}
	if !strings.Contains(log, "All is there") {
		t.Errorf("its log: %q", log)
	}
	const update = "C.UTF-8 C -o DPkg::Lock::Timeout=600 -q update\n"
	if !strings.HasPrefix(calls, strings.Repeat(update, 3)) || !strings.HasSuffix(calls, " install curl\n") || strings.Count(calls, "\n") != 4 {
		t.Errorf("it called %q", calls)
	}
	if out, _, calls = install("E: Unable to locate package curl"); !strings.Contains(out, "Failed: apt_get install curl") || strings.Count(calls, "\n") != 2 {
		t.Errorf("another error: %q, %q", out, calls)
	}
}

func TestPackageChecks(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum is not installed")
	}
	const (
		deb      = "innkeeper_0.1.0_amd64.deb"
		cosign3  = `if [ "$1" = version ]; then echo "GitVersion:    v3.1.6"; exit 0; fi; printf '%s\n' "$@" >"$ARGS"`
		cosign2  = `if [ "$1" = version ]; then echo "GitVersion:    v2.5.0"; fi`
		badSig   = `if [ "$1" = version ]; then echo "GitVersion:    v3.1.6"; exit 0; fi; exit 1`
		curlOK   = `while [ $# -gt 1 ]; do if [ "$1" = -o ]; then out=$2; fi; shift; done; echo '{}' >"$out"`
		curlFail = `exit 22`
		anyTag   = `^https://github\.com/yacineoualid/innkeeper/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`
	)
	// release makes a folder with a package, its SHA256SUMS and, if bundle,
	// a signature bundle.
	release := func(t *testing.T, bundle bool) string {
		dir := t.TempDir()
		files := map[string]string{
			deb: "package\n",
			// sha256sum of "package\n", after another file's line.
			"SHA256SUMS": strings.Repeat("0", 64) + "  other.deb\n" +
				"4e9416efcf77b84013f263e1f9008c656861298be5aabc82f458e6e47c60d9ff  " + deb + "\n",
		}
		if bundle {
			files["SHA256SUMS.sigstore.json"] = "{}\n"
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	tests := []struct {
		name     string
		bundle   bool
		commands map[string]string
		release  string
		download bool
		code     int
		want     string
		args     []string
	}{
		{name: "no cosign", want: "cosign is not installed"},
		{name: "old cosign", commands: map[string]string{"cosign": cosign2}, bundle: true, want: "needs cosign 3 or later"},
		{name: "--from without a bundle", commands: map[string]string{"cosign": cosign3}, want: "no SHA256SUMS.sigstore.json, so the signature was not checked"},
		{
			name: "--from with a bundle", commands: map[string]string{"cosign": cosign3}, bundle: true,
			want: "release workflow signed SHA256SUMS",
			args: []string{"verify-blob", "--certificate-identity-regexp\n" + anyTag + "\n", "--certificate-oidc-issuer\nhttps://token.actions.githubusercontent.com\n"},
		},
		{
			name: "download of a version", commands: map[string]string{"cosign": cosign3, "curl": curlOK}, release: "v0.1.0", download: true,
			want: "release workflow signed SHA256SUMS",
			args: []string{"--certificate-identity\nhttps://github.com/yacineoualid/innkeeper/.github/workflows/release.yml@refs/tags/v0.1.0\n"},
		},
		{
			name: "with the Innkeeper that is there", commands: map[string]string{"cosign": badSig, "ik-update": `printf '%s ' "$@" >"$ARGS"`}, bundle: true,
			want: "release workflow signed SHA256SUMS", args: []string{"verify /"},
		},
		{
			name: "and a version", commands: map[string]string{"ik-update": `printf '%s ' "$3" "$#" >"$ARGS"`, "curl": curlOK}, release: "v0.2.0-rc.1", download: true,
			want: "release workflow signed SHA256SUMS", args: []string{"0.2.0-rc.1 3 "},
		},
		{name: "which says no", commands: map[string]string{"cosign": cosign3, "ik-update": "exit 1"}, bundle: true, code: 1, want: "is not from Innkeeper's release workflow; nothing was installed"},
		{name: "and there is no bundle", commands: map[string]string{"ik-update": "exit 1", "curl": curlFail}, download: true, code: 1, want: "the release has no signature"},
		{name: "download without a bundle", commands: map[string]string{"cosign": cosign3, "curl": curlFail}, download: true, code: 1, want: "the release has no signature"},
		{name: "bad signature", commands: map[string]string{"cosign": badSig}, bundle: true, code: 1, want: "is not from Innkeeper's release workflow; nothing was installed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := release(t, tt.bundle)
			call := []string{"verify_signature", dir}
			if tt.download {
				call = append(call, "https://github.com/yacineoualid/innkeeper/releases/download/v0.1.0")
			}
			code, out, args := harness(t, tt.commands, tt.release, call...)
			if code != tt.code || !strings.Contains(out, tt.want) {
				t.Errorf("verify_signature = %d %q, want %d and %q", code, out, tt.code, tt.want)
			}
			for _, a := range tt.args {
				if !strings.Contains(args, a) {
					t.Errorf("cosign arguments lack %q:\n%s", a, args)
				}
			}
		})
	}

	t.Run("checksums", func(t *testing.T) {
		dir := release(t, false)
		if code, out, _ := harness(t, nil, "", "check_sums", dir, deb); code != 0 || !strings.Contains(out, "Checked the packages") {
			t.Errorf("check_sums = %d %q", code, out)
		}
		if code, out, _ := harness(t, nil, "", "check_sums", dir, "innkeeper_9.9.9_amd64.deb"); code != 1 || !strings.Contains(out, "SHA256SUMS lists no innkeeper_9.9.9_amd64.deb") {
			t.Errorf("check_sums of an unlisted file = %d %q", code, out)
		}
		if err := os.WriteFile(filepath.Join(dir, deb), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, out, _ := harness(t, nil, "", "check_sums", dir, deb); code != 1 || !strings.Contains(out, "do not match SHA256SUMS") {
			t.Errorf("check_sums of a changed file = %d %q", code, out)
		}
	})
}
