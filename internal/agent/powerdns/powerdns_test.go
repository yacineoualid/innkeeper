// SPDX-License-Identifier: AGPL-3.0-only

package powerdns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
	if strings.Contains(cmd, " install ") {
		// As the package does, unless its unit is masked.
		if to, err := os.Readlink(filepath.Join(f.root, "etc/systemd/system/pdns.service")); err != nil || to != "/dev/null" {
			f.cmds = append(f.cmds, "it starts by itself")
		}
		_ = os.MkdirAll(filepath.Join(f.root, "usr/sbin"), 0o750)
		_ = os.WriteFile(filepath.Join(f.root, binary), nil, 0o600)
	}
	for part, err := range f.fail {
		if strings.Contains(cmd, part) {
			return err
		}
	}
	return nil
}

var (
	noble = OS{ID: "ubuntu", VersionID: "24.04", Codename: "noble"}
	alma  = OS{ID: "almalinux", IDLike: []string{"rhel"}, VersionID: "9.7"}
)

func testServer(t *testing.T, o OS) (*Server, *fakeRunner) {
	t.Helper()
	run := &fakeRunner{root: t.TempDir(), fail: map[string]error{}}
	return &Server{
		Root: run.root, OS: o, Run: run, Wait: time.Millisecond,
		Addresses: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("2001:db8::10"), netip.MustParseAddr("192.0.2.10")}, nil
		},
		Free: func(context.Context, netip.Addr) error { return nil },
		API:  func(context.Context, string, string, any, any) error { return nil },
	}, run
}

func (f *fakeRunner) since(n int) string { return strings.Join(f.cmds[n:], "\n") }

func TestEnsure(t *testing.T) {
	for _, tc := range []struct {
		os               OS
		repo, conf, want string
	}{
		{
			noble, "etc/apt/sources.list.d/innkeeper-powerdns.sources", "etc/powerdns/pdns.conf",
			`apt-get update -q
apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold pdns-server pdns-backend-lmdb
systemctl daemon-reload
chown root:pdns /etc/powerdns/pdns.conf
systemctl daemon-reload
systemctl enable pdns.service
systemctl restart pdns.service`,
		},
		{
			alma, "etc/yum.repos.d/innkeeper-powerdns.repo", "etc/pdns/pdns.conf",
			`dnf install -y -q epel-release
dnf install -y -q --setopt=install_weak_deps=False pdns pdns-backend-lmdb
systemctl daemon-reload
chown root:pdns /etc/pdns/pdns.conf
systemctl daemon-reload
systemctl enable pdns.service
systemctl restart pdns.service`,
		},
	} {
		t.Run(tc.os.ID, func(t *testing.T) {
			s, run := testServer(t, tc.os)
			if s.Installed() || s.Changed() {
				t.Fatal("there in an empty root")
			}
			if err := s.Ensure(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := run.since(0); got != tc.want {
				t.Errorf("ran\n%s\nwant\n%s", got, tc.want)
			}
			read := func(p string) string {
				b, err := os.ReadFile(s.path(p))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			lay, _ := layoutOf(tc.os)
			if !strings.Contains(read(tc.repo), "auth-51") || !strings.Contains(read(tc.repo), lay.keyFile) || read(lay.keyFile) != string(signingKey) {
				t.Errorf("the repository:\n%s", read(tc.repo))
			}
			settings := read(tc.conf)
			for _, want := range []string{"local-address=127.0.0.1,192.0.2.10,2001:db8::10\n", "\nwebserver-address=/run/pdns/api.sock\n", "\nsecurity-poll-suffix=\n", "\nversion-string=anonymous\n"} {
				if !strings.Contains(settings, want) {
					t.Errorf("the settings lack %q", want)
				}
			}
			if fi, err := os.Stat(s.path(tc.conf)); err != nil || fi.Mode().Perm() != 0o640 {
				t.Errorf("the settings, with the key: %v, %v", fi.Mode(), err)
			}
			if !strings.Contains(read(dropInFile), "RuntimeDirectoryMode=0750\n") {
				t.Error("everybody gets at the socket")
			}
			if _, err := os.Lstat(s.path("etc/systemd/system/pdns.service")); err == nil {
				t.Error("the unit is still masked")
			}

			// Once ready, nothing; for a new process, only that it runs, with the
			// same key.
			n := len(run.cmds)
			if err := s.Ensure(t.Context()); err != nil || len(run.cmds) != n {
				t.Errorf("again: %v, %s", err, run.since(n))
			}
			s.ready.Store(false)
			if err := s.Ensure(t.Context()); err != nil || strings.Contains(run.since(n), "restart") || !strings.Contains(run.since(n), "systemctl start pdns.service") || read(tc.conf) != settings {
				t.Errorf("for a new process: %v\n%s", err, run.since(n))
			}

			// Another address.
			if s.Changed() {
				t.Error("changed without a change")
			}
			s.Addresses = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.0.2.77")}, nil }
			if !s.Changed() {
				t.Error("another address was not noticed")
			}
			n = len(run.cmds)
			if err := s.Ensure(t.Context()); err != nil || !strings.HasSuffix(run.since(n), "systemctl restart pdns.service") || !strings.Contains(read(tc.conf), "local-address=127.0.0.1,192.0.2.77\n") {
				t.Errorf("with another address: %v\n%s", err, run.since(n))
			}

			// A restart that failed is made up for.
			s.Addresses = func() ([]netip.Addr, error) { return nil, nil }
			s.Changed()
			run.fail["restart pdns"] = errors.New("exit status 1")
			if err := s.Ensure(t.Context()); err == nil {
				t.Error("a failed restart went unnoticed")
			}
			delete(run.fail, "restart pdns")
			n = len(run.cmds)
			if err := s.Ensure(t.Context()); err != nil || !strings.HasSuffix(run.since(n), "systemctl restart pdns.service") {
				t.Errorf("after a failed restart: %v\n%s", err, run.since(n))
			}
			n = len(run.cmds)
			if err := s.Stop(t.Context()); err != nil || run.since(n) != "systemctl disable --now pdns.service" || s.ready.Load() {
				t.Errorf("Stop: %v, %s", err, run.since(n))
			}
		})
	}
}

func TestEnsureElsewhere(t *testing.T) {
	for _, o := range []OS{{ID: "debian", VersionID: "13"}, {ID: "rocky", VersionID: "10.1"}, {ID: "ubuntu", VersionID: "24.04"}} {
		s, run := testServer(t, o)
		if err := s.Ensure(t.Context()); err == nil || run.cmds != nil {
			t.Errorf("%+v: %v, %v", o, err, run.cmds)
		}
	}
	// Another name server is there.
	s, run := testServer(t, noble)
	taken := true
	s.Free = func(_ context.Context, a netip.Addr) error {
		if taken && a == netip.MustParseAddr("192.0.2.10") {
			return syscall.EADDRINUSE
		}
		return nil
	}
	if err := s.Ensure(t.Context()); !errors.Is(err, ErrTaken) || !strings.Contains(err.Error(), "port 53 of 192.0.2.10") || run.cmds != nil {
		t.Errorf("with another name server: %v, %v", err, run.cmds)
	}
	taken = false
	run.fail["apt-get install"] = errors.New("no network")
	if err := s.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "install PowerDNS: no network") {
		t.Errorf("without a network: %v", err)
	}
	if _, err := os.Lstat(s.path("etc/systemd/system/pdns.service")); err == nil {
		t.Error("the unit stays masked after a failed installation")
	}
}

func TestZones(t *testing.T) {
	s, _ := testServer(t, noble)
	var asks []string
	have := `{"name": "example.com.", "kind": "Native", "rrsets": [
		{"name": "example.com.", "type": "SOA", "ttl": 3600, "records": [{"content": "ns1.host.example. hostmaster.example.com. 7 10800 3600 1209600 3600"}]},
		{"name": "example.com.", "type": "NS", "ttl": 3600, "records": [{"content": "ns2.host.example."}, {"content": "ns1.host.example."}]},
		{"name": "h.example.com.", "type": "HTTPS", "ttl": 60, "records": [{"content": "1 . alpn=h2,h3 port=8443"}]},
		{"name": "_25._tcp.example.com.", "type": "TLSA", "ttl": 60, "records": [{"content": "3 1 1 abab"}]},
		{"name": "old.example.com.", "type": "A", "ttl": 60, "records": [{"content": "192.0.2.1"}]}]}`
	var fail error
	s.API = func(_ context.Context, method, path string, body, into any) error {
		b, _ := json.Marshal(body)
		if body == nil {
			b = nil
		}
		asks = append(asks, strings.TrimSpace(method+" "+strings.TrimPrefix(path, "/api/v1/servers/localhost")+" "+string(b)))
		if fail != nil {
			return fail
		}
		if method == http.MethodGet {
			if have == "" {
				return &refused{http.StatusNotFound, "Not Found"}
			}
			return json.Unmarshal([]byte(have), into)
		}
		return nil
	}
	did := func() string { d := strings.Join(asks, "\n"); asks = nil; return d }
	soa := RRSet{"example.com.", "SOA", 3600, []string{"ns1.host.example. hostmaster.example.com. 7 10800 3600 1209600 3600"}}
	ns := RRSet{"example.com.", "NS", 3600, []string{"ns1.host.example.", "ns2.host.example."}}
	https := RRSet{"h.example.com.", "HTTPS", 60, []string{`1 . port="8443" alpn="h2,h3"`}}
	tlsa := RRSet{"_25._tcp.example.com.", "TLSA", 60, []string{"3 1 1 ABAB"}}
	old := RRSet{"old.example.com.", "A", 60, []string{"192.0.2.1"}}

	if err := s.ApplyZone(t.Context(), Zone{Name: "example.com", Records: []RRSet{soa, ns, https, tlsa, old}}); err != nil || did() != "GET /zones/example.com." {
		t.Errorf("a zone that is as it should be: %v", err)
	}
	soa.Contents = []string{strings.Replace(soa.Contents[0], " 7 ", " 8 ", 1)}
	if err := s.ApplyZone(t.Context(), Zone{Name: "example.com", Records: []RRSet{soa, ns, https, tlsa, {"new.example.com.", "AAAA", 60, []string{"2001:db8::1"}}}}); err != nil {
		t.Fatal(err)
	}
	// What goes comes first: PowerDNS 5.1.8 takes no address at a name that is still an alias.
	if got, want := did(), `GET /zones/example.com.
PATCH /zones/example.com. {"rrsets":[`+
		`{"name":"old.example.com.","type":"A","ttl":0,"changetype":"DELETE","records":[]},`+
		`{"name":"example.com.","type":"SOA","ttl":3600,"changetype":"REPLACE","records":[{"content":"ns1.host.example. hostmaster.example.com. 8 10800 3600 1209600 3600","disabled":false}]},`+
		`{"name":"new.example.com.","type":"AAAA","ttl":60,"changetype":"REPLACE","records":[{"content":"2001:db8::1","disabled":false}]}]}`; got != want {
		t.Errorf("a change asks\n%s\nwant\n%s", got, want)
	}
	have = ""
	if err := s.ApplyZone(t.Context(), Zone{Name: "example.com", Records: []RRSet{old}}); err != nil {
		t.Fatal(err)
	}
	if got := did(); !strings.Contains(got, `POST /zones?rrsets=false {"name":"example.com.","kind":"Native","nameservers":[],"soa_edit":"","soa_edit_api":"","api_rectify":false,"master_tsig_key_ids":[],"rrsets":[{"name":"old.example.com."`) || !strings.HasSuffix(got, "\nPUT /cache/flush?domain=example.com.") {
		t.Errorf("a new zone asks\n%s", got)
	}
	fail = &refused{http.StatusNotFound, "Not Found"}
	if err := s.DeleteZone(t.Context(), "example.com"); err != nil || did() != "DELETE /zones/example.com." {
		t.Errorf("one that is gone: %v", err)
	}
	// What it refuses says nothing of whether it runs.
	s.ready.Store(true)
	fail = &refused{http.StatusUnprocessableEntity, "Not in expected format"}
	if err := s.DeleteZone(t.Context(), "example.com"); err == nil || !s.ready.Load() {
		t.Errorf("a refusal: %v, ready %v", err, s.ready.Load())
	}
	fail = errors.New("PowerDNS does not run")
	if _, err := s.Zones(t.Context()); err == nil || s.ready.Load() {
		t.Errorf("when it does not run: %v, ready %v", err, s.ready.Load())
	}
	fail, have = nil, `[{"name": "example.com."}, {"name": "example.org."}]`
	if z, err := s.Zones(t.Context()); err != nil || !slices.Equal([]bool{z["example.com"], z["example.org"], z["example.net"]}, []bool{true, true, false}) {
		t.Errorf("Zones = %v, %v", z, err)
	}
}

// TestWritten: PowerDNS takes these records only as it writes them itself. Each
// of these was tried with PowerDNS 5.1.8.
func TestWritten(t *testing.T) {
	for in, want := range map[string]string{
		`1 . port=8443 alpn="h3,h2" ipv4hint="192.0.2.1,192.0.2.2" ipv6hint=2001:db8::1 no-default-alpn`: `1 . alpn=h3,h2 no-default-alpn port=8443 ipv4hint=192.0.2.1,192.0.2.2 ipv6hint=2001:db8::1`,
		`1 . mandatory="alpn,port" alpn="h2" port="443"`:                                                 `1 . mandatory=alpn,port alpn=h2 port=443`,
		`1 . ech="AEX+DQBBpQAgACCB" alpn="h2"`:                                                           `1 . alpn=h2 ech="AEX+DQBBpQAgACCB"`,
		`1 . alpn="h2" dohpath="/dns-query{?dns}" ohttp`:                                                 `1 . alpn=h2 dohpath="/dns-query{?dns}" ohttp`,
		`0 www.example.com.`: `0 www.example.com.`,
	} {
		for _, typ := range []string{"HTTPS", "SVCB"} {
			if got := written(RRSet{Name: "h.example.com.", Type: typ, TTL: 60}, in); got != want {
				t.Errorf("%s %s: %s, want %s", typ, in, got, want)
			}
		}
	}
	if got := written(RRSet{Type: "TXT"}, `"a=b"`); got != `"a=b"` {
		t.Errorf("another type: %s", got)
	}
}
