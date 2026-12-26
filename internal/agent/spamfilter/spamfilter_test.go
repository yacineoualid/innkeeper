// SPDX-License-Identifier: AGPL-3.0-only

package spamfilter

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	root string
	cmds []string
	fail map[string]error // by a part of the command
}

func (f *fakeRunner) Run(_ context.Context, _ []string, name string, args ...string) error {
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.cmds = append(f.cmds, cmd)
	for part, err := range f.fail {
		if strings.Contains(cmd, part) {
			return err
		}
	}
	if name == "apt-get" && args[0] == "install" || name == "dnf" && strings.Contains(cmd, "unbound") {
		for _, p := range []string{rspamdBin, "/usr/bin/redis-server", "/usr/sbin/unbound"} {
			_ = os.MkdirAll(filepath.Join(f.root, filepath.Dir(p)), 0o750)
			_ = os.WriteFile(filepath.Join(f.root, p), nil, 0o600)
		}
		// Ubuntu's packages start what is not masked.
		for _, u := range []string{Service, "redis-server.service", "unbound.service", "unbound-resolvconf.service"} {
			if to, err := os.Readlink(filepath.Join(f.root, "etc/systemd/system", u)); name == "apt-get" && (err != nil || to != "/dev/null") {
				f.cmds = append(f.cmds, u+" starts by itself")
			}
		}
	}
	return nil
}

func testServer(t *testing.T, o OS) (*Server, *fakeRunner) {
	t.Helper()
	run := &fakeRunner{root: t.TempDir(), fail: map[string]error{}}
	if err := os.MkdirAll(filepath.Join(run.root, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run.root, "etc/resolv.conf"), []byte("# x\nsearch x\nnameserver fe80::1\nnameserver 127.0.0.53\nnameserver 192.0.2.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Server{
		Root: run.root, OS: o, Run: run, Wait: time.Millisecond, NamesWait: time.Millisecond,
		Names: func(context.Context, netip.Addr) error { return nil },
		Ask: func(_ context.Context, path string, into any) error {
			if path != "/stat" {
				return errors.New("asked for " + path)
			}
			return json.Unmarshal([]byte(`{"learned":9,"statfiles":[{"revision":7,"symbol":"BAYES_HAM"},{"revision":2,"symbol":"BAYES_SPAM"}]}`), into)
		},
	}, run
}

func TestEnsure(t *testing.T) {
	for name, tc := range map[string]struct {
		os   OS
		want []string
		has  map[string]string // a part of each file
		// store is the folder of Redis's data below /var/lib.
		store string
	}{
		"ubuntu": {
			OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"},
			[]string{
				"apt-get update -q",
				"apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold rspamd redis-server unbound",
				"systemctl daemon-reload",
				"systemctl disable redis-server.service unbound.service unbound-resolvconf.service",
			},
			map[string]string{
				"etc/apt/sources.list.d/innkeeper-rspamd.sources":       "URIs: https://rspamd.com/apt-stable/\nSuites: noble\n",
				"etc/apt/preferences.d/innkeeper-rspamd":                "Package: *\nPin: origin rspamd.com\nPin-Priority: -1\n",
				"etc/apt/keyrings/innkeeper-rspamd.asc":                 "BEGIN PGP PUBLIC KEY BLOCK",
				"etc/systemd/system/innkeeper-spam-store.service":       "ExecStart=/usr/bin/setpriv --nnp /usr/bin/redis-server --port 0 --unixsocket /run/innkeeper-spam/redis.sock ",
				"etc/rspamd/override.d/redis.conf":                      `servers = "/run/innkeeper-spam/redis.sock";`,
				"etc/rspamd/override.d/worker-controller.inc":           `bind_socket = "/run/rspamd/innkeeper.sock mode=0660";`,
				"etc/rspamd/override.d/options.inc":                     `nameserver = "127.0.0.55:53:1";`,
				"etc/rspamd/override.d/rbl.conf":                        "RSPAMD_URIBL { enabled = false; }",
				"etc/unbound/innkeeper.d/00-innkeeper.conf":             "# Yours go beside this one.\n",
				"etc/unbound/innkeeper.conf":                            "interface: 127.0.0.55\n",
				"etc/systemd/system/rspamd.service.d/50-innkeeper.conf": "Group=innkeeper-mail\nSupplementaryGroups=_rspamd\n",
			},
			"innkeeper-spam",
		},
		"almalinux": {
			OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.7"},
			[]string{"dnf install -y -q epel-release", "dnf install -y -q --setopt=install_weak_deps=False rspamd redis unbound"},
			map[string]string{
				"etc/yum.repos.d/innkeeper-rspamd.repo":           "baseurl=https://rspamd.com/rpm-stable/centos-9/$basearch/\n",
				"etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-rspamd":    "BEGIN PGP PUBLIC KEY BLOCK",
				"etc/systemd/system/innkeeper-spam-store.service": "ReadWritePaths=/var/lib/redis/innkeeper\n",
				"etc/rspamd/override.d/redis.conf":                `servers = "/run/redis/innkeeper/redis.sock";`,
			},
			"redis/innkeeper",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, run := testServer(t, tc.os)
			if err := s.Ensure(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := append(slices.Clone(tc.want),
				"systemctl daemon-reload",
				"install -d -m 0700 -o redis -g _rspamd /var/lib/"+tc.store,
				"systemctl enable rspamd.service innkeeper-spam-store.service innkeeper-spam-dns.service",
				"systemctl restart innkeeper-spam-store.service", "systemctl restart innkeeper-spam-dns.service", "systemctl restart rspamd.service",
			)
			if !slices.Equal(run.cmds, want) {
				t.Errorf("ran\n%s\nwant\n%s", strings.Join(run.cmds, "\n"), strings.Join(want, "\n"))
			}
			for p, part := range tc.has {
				if b, err := os.ReadFile(filepath.Join(run.root, p)); err != nil || !strings.Contains(string(b), part) {
					t.Errorf("%s: %v, has\n%s", p, err, b)
				}
			}
			for _, u := range []string{"rspamd.service", "unbound.service"} {
				if _, err := os.Lstat(filepath.Join(run.root, "etc/systemd/system", u)); err == nil {
					t.Errorf("%s is still masked", u)
				}
			}

			run.cmds = nil
			if err := s.Ensure(t.Context()); err != nil {
				t.Fatal(err)
			}
			if again := []string{"systemctl start innkeeper-spam-store.service", "systemctl start innkeeper-spam-dns.service", "systemctl start rspamd.service"}; !slices.Equal(run.cmds, again) {
				t.Errorf("the second time ran %q", run.cmds)
			}

			// Where only the system's resolver gets an answer, Rspamd asks that one.
			silent := map[string]bool{resolver: true}
			s.Names = func(_ context.Context, a netip.Addr) error {
				if silent[a.String()] {
					return errors.New("no answer")
				}
				return nil
			}
			for _, step := range []struct {
				what, want string
				restart    bool
			}{{"its own is silent", "127.0.0.53", true}, {"it still is", "127.0.0.53", false}, {"both are", resolver, true}, {"none is", resolver, false}} {
				switch step.what {
				case "both are":
					silent["127.0.0.53"] = true
				case "none is":
					silent = nil
				}
				run.cmds = nil
				if err := s.Ensure(t.Context()); err != nil {
					t.Fatal(err)
				}
				b, _ := os.ReadFile(filepath.Join(run.root, "etc/rspamd/override.d/options.inc"))
				if slices.Contains(run.cmds, "systemctl restart rspamd.service") != step.restart || !strings.Contains(string(b), `"`+step.want+`:53:1"`) {
					t.Errorf("%s: ran %q, asks\n%s", step.what, run.cmds, b)
				}
			}

			run.cmds = nil
			if err := s.Stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			if want := []string{"systemctl disable --now rspamd.service innkeeper-spam-store.service innkeeper-spam-dns.service"}; !slices.Equal(run.cmds, want) {
				t.Errorf("Stop ran %q", run.cmds)
			}
		})
	}
}

// Its resolver refuses who asks before it listens, which is no reason to ask another one:
// Rspamd would start again as soon as that is noticed, and learn nothing meanwhile.
func TestEnsureWaitsForItsResolver(t *testing.T) {
	s, run := testServer(t, OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"})
	s.NamesWait = 10 * time.Second
	early := 3
	s.Names = func(_ context.Context, a netip.Addr) error {
		if a.String() != resolver {
			t.Errorf("%s was asked", a)
		} else if early--; early >= 0 {
			return errors.New("connection refused")
		}
		return nil
	}
	for i := range 2 {
		run.cmds = nil
		if err := s.Ensure(t.Context()); err != nil {
			t.Fatal(err)
		}
		if restarted := slices.Contains(run.cmds, "systemctl restart rspamd.service"); restarted != (i == 0) {
			t.Errorf("time %d: ran %q", i+1, run.cmds)
		}
	}
	if b, err := os.ReadFile(filepath.Join(run.root, "etc/rspamd/override.d/options.inc")); err != nil || !strings.Contains(string(b), `"`+resolver+`:53:1"`) {
		t.Errorf("asks %v\n%s", err, b)
	}
}

func TestEnsureFails(t *testing.T) {
	s, run := testServer(t, OS{ID: "debian", VersionID: "12"})
	if err := s.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "not supported on debian 12") {
		t.Errorf("on Debian: %v", err)
	}
	if err := s.Stop(t.Context()); err != nil || len(run.cmds) != 0 {
		t.Errorf("Stop of what never was: %v, %q", err, run.cmds)
	}
	s, run = testServer(t, OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"})
	run.fail["install"] = errors.New("no way to rspamd.com")
	if err := s.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "no way to rspamd.com") {
		t.Errorf("without packages: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(run.root, "etc/systemd/system/unbound.service")); err == nil {
		t.Error("what could not be installed stays masked")
	}
	delete(run.fail, "install")
	run.fail["restart rspamd"] = errors.New("it does not start")
	if err := s.Ensure(t.Context()); err == nil {
		t.Error("nobody says that it does not start")
	}
	delete(run.fail, "restart rspamd")
	run.cmds = nil
	if err := s.Ensure(t.Context()); err != nil || !slices.Contains(run.cmds, "systemctl restart rspamd.service") {
		t.Errorf("the next time: %v, %q", err, run.cmds)
	}
	s.ready = false
	s.Ask = func(context.Context, string, any) error { return errors.New("connection refused") }
	if err := s.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "Rspamd does not answer: connection refused") {
		t.Errorf("one that does not answer: %v", err)
	}
}

// TestKeepsOthers: Redis and Unbound that somebody has already go on.
func TestKeepsOthers(t *testing.T) {
	s, run := testServer(t, OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"})
	unit := filepath.Join(run.root, "usr/lib/systemd/system/redis-server.service")
	if err := os.MkdirAll(filepath.Dir(unit), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(run.cmds, "systemctl disable unbound.service unbound-resolvconf.service") {
		t.Errorf("ran %q", run.cmds)
	}
}

func TestLearned(t *testing.T) {
	s, _ := testServer(t, OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"})
	if k, err := s.Learned(t.Context()); err != nil || k != (Knowledge{Spam: 2, Good: 7}) {
		t.Errorf("%+v, %v", k, err)
	}
}
