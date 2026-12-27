// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
)

// hostTest is a host in a folder, whose commands say what they are told to.
type hostTest struct {
	*Host
	t    *testing.T
	ran  []string
	says map[string]string // by the start of a command
	fail string            // the start of the one that fails
	log  strings.Builder

	routes []edgeapi.Route
	certs  []edgeapi.Certificate
	noEdge bool
}

func newHost(t *testing.T, deb bool) *hostTest {
	t.Helper()
	h := &hostTest{t: t, says: map[string]string{}}
	h.Host = &Host{root: t.TempDir(), deb: deb, arch: "amd64", log: &h.log, edge: h}
	h.output = func(_ context.Context, name string, args ...string) (string, error) {
		c := strings.Join(append([]string{name}, args...), " ")
		h.ran = append(h.ran, c)
		said := ""
		for start, s := range h.says {
			if strings.HasPrefix(c, start) {
				said = s
			}
		}
		if h.fail != "" && strings.HasPrefix(c, h.fail) {
			return said, errors.New("exit status 1")
		}
		return said, nil
	}
	h.run = func(ctx context.Context, name string, args ...string) error {
		_, err := h.output(ctx, name, args...)
		return err
	}
	return h
}

func (h *hostTest) Routes(context.Context) ([]edgeapi.Route, error) {
	if h.noEdge {
		return nil, edgeapi.ErrNotRunning
	}
	return h.routes, nil
}

func (h *hostTest) Certificates(context.Context) ([]edgeapi.Certificate, error) { return h.certs, nil }

func (h *hostTest) write(name, text string) {
	h.t.Helper()
	at := h.path(name)
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

const coreWanted = "/etc/systemd/system/multi-user.target.wants/innkeeper-core.service"

func TestPackages(t *testing.T) {
	for _, tt := range []struct {
		deb  bool
		says string
	}{{true, "0.2.0~rc.1"}, {false, "0.2.0~rc.1"}} {
		h := newHost(t, tt.deb)
		h.says["dpkg-query"], h.says["rpm"] = tt.says, tt.says
		got, main, err := h.Packages(t.Context())
		if err != nil || main || len(got) != 1 || got[agentPackage] != "0.2.0-rc.1" {
			t.Errorf("a server that joined: %q, %v, %v", got, main, err)
		}
		h.write(coreWanted, "")
		got, main, err = h.Packages(t.Context())
		if err != nil || !main || len(got) != 3 || got[corePackage] != "0.2.0-rc.1" {
			t.Errorf("the main server: %q, %v, %v", got, main, err)
		}
		h.fail = strings.Fields(h.ran[0])[0]
		if _, _, err := h.Packages(t.Context()); err == nil {
			t.Error("a package that is not there")
		}
	}
	if got := newHost(t, false).PackageFile("innkeeper"); got != "innkeeper-[0-9]*.x86_64.rpm" {
		t.Errorf("an rpm is %q", got)
	}
}

func TestBusy(t *testing.T) {
	h := newHost(t, true)
	if who, err := h.Busy(); who != "" || err != nil {
		t.Errorf("without locks: %q, %v", who, err)
	}
	h.write("/var/lib/dpkg/lock-frontend", "")
	if who, err := h.Busy(); who != "" || err != nil {
		t.Errorf("nobody holds it: %q, %v", who, err)
	}
	f, err := os.OpenFile(h.path("/var/lib/dpkg/lock-frontend"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	// One of the open file, which the asking of this very process sees too.
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
		t.Fatal(err)
	}
	if who, err := h.Busy(); who == "" || err != nil {
		t.Errorf("another program holds it: %q, %v", who, err)
	}
}

func TestReady(t *testing.T) {
	h := newHost(t, true)
	if err := h.Ready(t.Context(), "/r/0.3.0"); err != nil {
		t.Error(err)
	}
	if want := "bash /r/0.3.0/install.sh --from /r/0.3.0 --unsupported-os --check"; h.ran[0] != want {
		t.Errorf("ran %q, want %q", h.ran[0], want)
	}
	h.fail = "bash"
	h.says["bash"] = "Innkeeper installer\n\n  pass  Fine\n  FAIL  0.5 GiB free on /: an upgrade needs at least 1 GB.\n  warn  Hm\n        FAIL?\n  FAIL  No DNS.\n        Mend it.\n"
	if err := h.Ready(t.Context(), "/r/0.3.0"); err == nil || err.Error() != "0.5 GiB free on /: an upgrade needs at least 1 GB. No DNS." {
		t.Errorf("got %v", err)
	}
	if !strings.Contains(h.log.String(), "Mend it.") {
		t.Error("the log does not have it all")
	}
	h.says["bash"] = ""
	if err := h.Ready(t.Context(), "/r/0.3.0"); err == nil || !strings.Contains(err.Error(), "exit status 1") {
		t.Errorf("without a word: %v", err)
	}
}

func TestHosts(t *testing.T) {
	h := newHost(t, true)
	h.routes = []edgeapi.Route{{Host: "shop.test"}, {Host: "www.shop.test", Redirect: "https://shop.test"}, {Host: "closed.test", Lock: "x"}, {Host: "new.test"}, {Host: "alice.test"}, {Host: "calm-otter.sites.test"}}
	for _, name := range []string{"shop.test", "www.shop.test", "closed.test", "alice.test", "*.sites.test"} {
		h.certs = append(h.certs, edgeapi.Certificate{Host: name})
	}
	h.write(edgeEnv, "INNKEEPER_EDGE_PANEL=panel.test\n")
	if got, err := h.Hosts(t.Context()); err != nil || !slices.Equal(got, []string{"alice.test", "calm-otter.sites.test", "shop.test", "panel.test"}) {
		t.Errorf("%q, %v", got, err)
	}
	h.noEdge = true
	if got, err := h.Hosts(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("without an edge: %q, %v", got, err)
	}
}

func TestRuns(t *testing.T) {
	h := newHost(t, true)
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	h.write(coreEnv, "INNKEEPER_LISTEN="+strings.TrimPrefix(srv.URL, "http://")+"\n")
	h.says["systemctl show"] = "ActiveState=active\nMainPID=7\n"
	if err := os.MkdirAll(h.path("/proc/7"), 0o700); err != nil {
		t.Fatal(err)
	}
	exe := func(to string) {
		t.Helper()
		_ = os.Remove(h.path("/proc/7/exe"))
		if err := os.Symlink(to, h.path("/proc/7/exe")); err != nil {
			t.Fatal(err)
		}
	}
	exe("/usr/bin/innkeeperd")
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	connected := func(agent, core string) {
		t.Helper()
		b, err := json.Marshal(state.Connected{Agent: agent, ControlPlane: core, At: at})
		if err != nil {
			t.Fatal(err)
		}
		h.write("/var/lib/innkeeper/agent/connected.json", string(b))
	}
	expect := func(main bool, want string) {
		t.Helper()
		got, err := h.Runs(t.Context(), "0.3.0", main)
		switch {
		case want == "" && (err != nil || !got.Equal(at)):
			t.Errorf("%v, %v", got, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("got %v, want an error with %q", err, want)
		}
	}
	expect(true, "has not connected")
	connected("0.3.0", "0.3.0")
	expect(true, "")
	if want := "systemctl show --property=ActiveState,MainPID innkeeper-edge.service"; h.ran[len(h.ran)-1] != want {
		t.Errorf("looked at %q, want %q", h.ran[len(h.ran)-1], want)
	}
	connected("0.2.0", "0.2.0")
	expect(true, "the agent of 0.3.0 has not connected")
	connected("0.3.0", "0.2.0")
	expect(true, "the control plane is still of version 0.2.0")
	expect(false, "") // its main server is another one, which may be older
	connected("0.3.0", "0.3.0")
	status = http.StatusInternalServerError
	expect(true, "the panel answered 500")
	srv.Close()
	expect(true, "the panel does not answer")
	expect(false, "")
	exe("/usr/bin/innkeeperd (deleted)")
	expect(false, "innkeeperd.service still runs the program of before")
	h.says["systemctl show"] = "ActiveState=activating\nMainPID=0\n"
	expect(false, "innkeeperd.service does not run")
}

func TestPutBack(t *testing.T) {
	packages := []string{"/r/0.2.0/innkeeper-agent.pkg", "/r/0.2.0/innkeeper.pkg"}
	for _, tt := range []struct {
		name  string
		deb   bool
		main  bool
		copy  string
		wants []string
	}{
		{"Ubuntu", true, true, "before-update-20261225T100000-v39.dump", []string{
			"systemctl stop innkeeper-core.service",
			"dpkg --configure -a --force-confdef --force-confold",
			"apt-get -y -q --allow-downgrades --reinstall -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold install /r/0.2.0/innkeeper-agent.pkg /r/0.2.0/innkeeper.pkg",
			"runuser -u innkeeper -- innkeeper-core load-copy --file /var/lib/innkeeper/core/copies/before-update-20261225T100000-v39.dump",
			"systemctl reset-failed innkeeperd.service innkeeper-edge.service innkeeper-core.service",
			"systemctl start innkeeperd.service innkeeper-edge.service innkeeper-core.service",
		}},
		{"AlmaLinux, and the database is as it was", false, true, "", []string{
			"systemctl stop innkeeper-core.service",
			"rpm -U --oldpackage --replacepkgs /r/0.2.0/innkeeper-agent.pkg /r/0.2.0/innkeeper.pkg",
			"systemctl reset-failed innkeeperd.service innkeeper-edge.service innkeeper-core.service",
			"systemctl start innkeeperd.service innkeeper-edge.service innkeeper-core.service",
		}},
		{"a server that joined", false, false, "", []string{
			"rpm -U --oldpackage --replacepkgs /r/0.2.0/innkeeper-agent.pkg /r/0.2.0/innkeeper.pkg",
			"systemctl reset-failed innkeeperd.service",
			"systemctl start innkeeperd.service",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHost(t, tt.deb)
			if err := h.PutBack(t.Context(), packages, tt.main, tt.copy); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(h.ran, tt.wants) {
				t.Errorf("ran\n%s\nwant\n%s", strings.Join(h.ran, "\n"), strings.Join(tt.wants, "\n"))
			}
		})
	}
	h := newHost(t, true)
	h.fail = "apt-get"
	if err := h.PutBack(t.Context(), packages, true, "x"); err == nil || !strings.HasPrefix(h.ran[len(h.ran)-1], "systemctl start") ||
		slices.ContainsFunc(h.ran, func(c string) bool { return strings.Contains(c, "load-copy") }) {
		t.Errorf("without the packages, what can run is to run: %v, %q", err, h.ran)
	}
}

func TestCommand(t *testing.T) {
	var log strings.Builder
	h := NewHost(&log)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the server is turned off: a command that began ends by itself
	if err := h.run(ctx, "sh", "-c", "echo $HOME; echo oops >&2"); err != nil {
		t.Error(err)
	}
	if want := "+ sh -c echo $HOME; echo oops >&2\n/root\noops\n"; log.String() != want {
		t.Errorf("the log is %q, want %q", log.String(), want)
	}
	err := h.run(t.Context(), "sh", "-c", "seq 1000; exit 3")
	if err == nil || err.Error() != "sh failed (exit status 3): 998 999 1000 See /var/log/innkeeper-update.log" {
		t.Errorf("got %v", err)
	}
	if _, err := h.output(t.Context(), "sh", "-c", "echo why >&2; exit 1"); err == nil || err.Error() != "why: exit status 1" {
		t.Errorf("got %v", err)
	}
}

func TestInstall(t *testing.T) {
	h := newHost(t, true)
	if err := h.Install(t.Context(), "/r/0.3.0"); err != nil || h.ran[0] != "bash /r/0.3.0/install.sh --from /r/0.3.0 --unsupported-os" {
		t.Errorf("%v, %q", err, h.ran)
	}
	for said, want := range map[string]string{
		"==> Starting the control plane\n\ninnkeeper-core did not start. Its last log lines:\n" +
			"Dec 25 09:18:22 vm innkeeper-core[1]: {\"level\":\"INFO\",\"msg\":\"copied\"}\n" +
			"Dec 25 09:18:22 vm innkeeper-core[1]: {\"level\":\"ERROR\",\"msg\":\"cannot start\",\"error\":\"migrate the database: no\"}\n" +
			"Dec 25 09:18:22 vm systemd[1]: innkeeper-core.service: Failed with result 'exit-code'.\n": "innkeeper-core did not start: migrate the database: no",
		"innkeeper-edge did not start. Its last log lines:\n":                       "innkeeper-edge did not start",
		"install.sh: the packages do not match SHA256SUMS; nothing was installed\n": "the packages do not match SHA256SUMS; nothing was installed",
		"Failed: apt-get\nE: no space\n":                                            "bash failed (exit status 1): Failed: apt-get E: no space See /var/log/innkeeper-update.log",
	} {
		h.run = func(context.Context, string, ...string) error {
			return &commandError{name: "bash", err: errors.New("exit status 1"), said: strings.TrimSpace(said)}
		}
		if err := h.Install(t.Context(), "/r/0.3.0"); err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}
