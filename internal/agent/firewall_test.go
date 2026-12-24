// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
)

const (
	tcp = firewallv1.Protocol_PROTOCOL_TCP
	udp = firewallv1.Protocol_PROTOCOL_UDP
)

// fakeNode is a node's nftables, sshd and other firewalls.
type fakeNode struct {
	*testing.T
	f     *firewall
	units *fakeUnits
	// loaded are the rules that nftables has.
	loaded string
	// calls are the programs that changed something.
	calls     []string
	listeners []listener
	sshd, ufw string
	socket    string
	refuse    error
}

func newFakeNode(t *testing.T) *fakeNode {
	n := &fakeNode{
		T: t, units: &fakeUnits{running: true, states: map[string]unitState{}}, sshd: "port 22\nlistenaddress 0.0.0.0:22\n",
		socket: "ActiveState=inactive\nListen=[::]:22 (Stream)\n", ufw: "Status: inactive\n",
	}
	root := t.TempDir()
	for _, p := range []string{nftProgram, "/usr/sbin/sshd", "/usr/sbin/ufw"} {
		n.write(root, p, "")
	}
	if err := os.MkdirAll(filepath.Join(root, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	n.f = newFirewall()
	n.f.root, n.f.units, n.f.log = root, n.units, slog.New(slog.DiscardHandler)
	n.f.listeners = func() ([]listener, error) { return n.listeners, nil }
	n.f.out = func(_ context.Context, name string, args ...string) (string, error) {
		switch cmd := strings.Join(append([]string{name}, args...), " "); {
		case cmd == "/usr/sbin/sshd -T":
			if n.sshd == "" {
				return "", errors.New("no hostkeys available")
			}
			return n.sshd, nil
		case strings.HasPrefix(cmd, "systemctl show --property=ActiveState,Listen ssh.socket"):
			return n.socket, nil
		case strings.HasSuffix(cmd, "ufw status"), strings.HasSuffix(cmd, "firewall-cmd --list-all"):
			return n.ufw, nil
		case strings.HasPrefix(cmd, nftProgram+" list table inet "+firewallTable):
			if n.loaded == "" {
				return "", errors.New("no such file or directory")
			}
			return n.loaded, nil
		default:
			t.Errorf("ran %q", cmd)
			return "", nil
		}
	}
	n.f.run = func(_ context.Context, name string, args ...string) error {
		cmd := strings.Join(append([]string{name}, args...), " ")
		n.calls = append(n.calls, cmd)
		switch {
		case strings.HasPrefix(cmd, nftProgram+" -c -f "):
			return n.refuse
		case strings.HasPrefix(cmd, nftProgram+" -f "):
			n.load(args[1])
		case name == "systemd-run":
			n.units.states[firewallUndo+".timer"] = unitState{Active: "active", Sub: "waiting"}
		}
		return nil
	}
	n.units.started = func(unit string) {
		if unit == FirewallUnit {
			n.load(firewallFile)
		}
	}
	return n
}

func (n *fakeNode) write(root, path, text string) {
	n.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		n.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		n.Fatal(err)
	}
}

func (n *fakeNode) load(file string) {
	n.Helper()
	b, err := os.ReadFile(n.f.path(file))
	if err != nil {
		n.Fatal(err)
	}
	n.loaded = ""
	if strings.Contains(string(b), "policy drop") {
		n.loaded = string(b)
	}
}

func (n *fakeNode) apply(spec *agentv1.FirewallSpec) Result {
	n.Helper()
	n.calls, n.units.calls = nil, nil
	return n.f.Apply(n.Context(), &agentv1.DesiredObject{Id: "n1", Spec: &agentv1.DesiredObject_Firewall{Firewall: spec}})
}

// open returns the ports that the loaded rules open, or "off".
func (n *fakeNode) open() string {
	if n.loaded == "" {
		return "off"
	}
	var out []string
	for line := range strings.Lines(n.loaded) {
		if f := strings.Fields(line); len(f) == 4 && f[1] == "dport" {
			out = append(out, f[2]+"/"+f[0])
		}
	}
	return strings.Join(out, " ")
}

func on(ports ...*agentv1.FirewallPort) *agentv1.FirewallSpec {
	return &agentv1.FirewallSpec{On: true, Ports: ports, ChosenAt: timestamppb.Now()}
}

func TestFirewall(t *testing.T) {
	n := newFakeNode(t)
	web := []*agentv1.FirewallPort{{Port: 443, Protocol: tcp}, {Port: 443, Protocol: udp}}
	res := n.apply(on(web...))
	if res.State != agentv1.ObjectState_OBJECT_STATE_READY || !res.Firewall.GetOn() || !slices.Equal(res.Firewall.GetSshPorts(), []uint32{22}) || n.open() != "22/tcp 443/tcp 443/udp" {
		t.Errorf("on: %+v, open %s", res, n.open())
	}
	if _, err := os.Lstat(n.f.path("/etc/systemd/system/multi-user.target.wants/" + FirewallUnit)); err != nil {
		t.Errorf("it does not start with the node: %v", err)
	}
	if res.Firewall.GetSshPasswords() {
		t.Error("sshd takes passwords")
	}
	n.sshd += "passwordauthentication yes\n"
	if res := n.apply(on(web...)); !res.Firewall.GetSshPasswords() {
		t.Error("nobody says that sshd takes passwords")
	}
	// The same again changes nothing.
	if n.apply(on(web...)); len(n.calls)+len(n.units.calls) != 0 {
		t.Errorf("the same again: %q %q", n.calls, n.units.calls)
	}
	// nftables's own service emptied the rules.
	n.loaded = ""
	n.f.check(t.Context())
	if n.open() == "off" {
		t.Error("the rules did not come back")
	}
	// sshd is on another port now, and its socket and another sshd on more.
	asked := ""
	n.f.useRequeue(func(kind, id string) { asked = kind + " " + id })
	n.sshd, n.socket = "port 2222\n", "ActiveState=active\nListen=0.0.0.0:2223 (Stream) [::]:2223 (Stream)\n"
	n.listeners = []listener{{protocol: tcp, port: 2224, program: "sshd", known: true}, {protocol: tcp, port: 2225, program: "sshd", uid: 1000, known: true}}
	if n.f.check(t.Context()); asked != "firewall n1" {
		t.Errorf("asked for %q", asked)
	}
	if n.apply(on(web...)); n.open() != "2222/tcp 2223/tcp 2224/tcp 443/tcp 443/udp" {
		t.Errorf("open %s", n.open())
	}
	n.sshd, n.socket, n.listeners = "", "", nil
	n.write(n.f.root, "/etc/ssh/sshd_config", "Port 2200\n")
	if n.apply(on(web...)); n.open() != "2200/tcp 443/tcp 443/udp" {
		t.Errorf("without sshd -T: open %s", n.open())
	}
	if err := os.Remove(n.f.path("/etc/ssh/sshd_config")); err != nil {
		t.Fatal(err)
	}
	if res := n.apply(on(web...)); res.State != agentv1.ObjectState_OBJECT_STATE_FAILED || res.Reason != reasonNoSSHPort || n.open() != "2200/tcp 443/tcp 443/udp" {
		t.Errorf("without a port of sshd: %+v, open %s", res, n.open())
	}
	if err := os.Remove(n.f.path("/usr/sbin/sshd")); err != nil {
		t.Fatal(err)
	}
	if res := n.apply(on(web...)); res.State != agentv1.ObjectState_OBJECT_STATE_READY || n.open() != "443/tcp 443/udp" {
		t.Errorf("without sshd: %+v, open %s", res, n.open())
	}
	if res := n.apply(&agentv1.FirewallSpec{}); res.State != agentv1.ObjectState_OBJECT_STATE_READY || res.Firewall.GetOn() || n.open() != "off" {
		t.Errorf("off: %+v, open %s", res, n.open())
	}
	n.apply(on())
	if res := n.f.Delete(t.Context(), nil); res.State != agentv1.ObjectState_OBJECT_STATE_DELETED || n.open() != "off" {
		t.Errorf("deleted: %+v, open %s", res, n.open())
	}
}

func TestFirewallTrial(t *testing.T) {
	n := newFakeNode(t)
	try := func(spec *agentv1.FirewallSpec) *agentv1.AgentResponse {
		t.Helper()
		n.calls = nil
		resp, ok := n.f.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_TryFirewall{TryFirewall: &agentv1.TryFirewallRequest{Spec: spec, BackAfter: durationpb.New(2 * time.Minute)}}})
		if !ok {
			t.Fatal("not known")
		}
		return resp
	}
	port := &agentv1.FirewallPort{Port: 8000, Protocol: tcp}
	if resp := try(on(port)); resp.GetTryFirewall() == nil || n.open() != "22/tcp 8000/tcp" {
		t.Errorf("trial: %v, open %s", resp, n.open())
	}
	// The way back came first, and leads to what was before: nothing.
	back := slices.IndexFunc(n.calls, func(c string) bool {
		return strings.HasPrefix(c, "systemd-run ") && strings.Contains(c, "--on-active=120 ") && strings.HasSuffix(c, nftProgram+" -f "+firewallFile)
	})
	if back < 0 || back > slices.Index(n.calls, nftProgram+" -f "+firewallTrialFile) {
		t.Errorf("calls %q", n.calls)
	}
	// Meanwhile the spec that is kept does not end the trial, nor does a look
	// at the rules.
	n.apply(&agentv1.FirewallSpec{}) // writes the file for the first time
	n.units.states[firewallUndo+".timer"] = unitState{Active: "active"}
	try(on(port))
	n.apply(&agentv1.FirewallSpec{})
	n.f.check(t.Context())
	if n.open() != "22/tcp 8000/tcp" {
		t.Errorf("during a trial: open %s", n.open())
	}
	// The timer goes back.
	n.load(firewallFile)
	n.units.states[firewallUndo+".timer"] = unitState{Active: "inactive"}
	if n.open() != "off" {
		t.Errorf("after the trial: open %s", n.open())
	}
	// Somebody keeps it: the new spec ends the trial.
	try(on(port))
	if n.apply(on(port)); n.open() != "22/tcp 8000/tcp" || !slices.Contains(n.units.calls, "stop "+firewallUndo+".timer") {
		t.Errorf("kept: open %s, calls %q", n.open(), n.units.calls)
	}
	// Somebody goes back at once.
	try(on())
	if resp, _ := n.f.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFirewallTrial{EndFirewallTrial: &agentv1.EndFirewallTrialRequest{}}}); resp.GetEndFirewallTrial() == nil || n.open() != "22/tcp 8000/tcp" {
		t.Errorf("gone back: %v, open %s", resp, n.open())
	}

	n.refuse = errors.New("syntax error")
	if resp := try(on()); !strings.Contains(resp.GetError().GetMessage(), "syntax error") || n.open() != "22/tcp 8000/tcp" {
		t.Errorf("refused: %v, open %s", resp, n.open())
	}
	n.refuse = nil
	n.ufw = "Status: active\n\nTo                         Action      From\n--                         ------      ----\nOpenSSH                    ALLOW       Anywhere\n"
	if resp := try(on()); !strings.Contains(resp.GetError().GetMessage(), "ufw") {
		t.Errorf("beside ufw: %v", resp)
	}
	n.ufw, n.sshd, n.socket = "Status: inactive\n", "", ""
	n.write(n.f.root, "/usr/sbin/sshd", "")
	if resp := try(on()); !strings.Contains(resp.GetError().GetMessage(), "sshd") {
		t.Errorf("without a port of sshd: %v", resp)
	}
	if resp, _ := n.f.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_TryFirewall{TryFirewall: &agentv1.TryFirewallRequest{Spec: on()}}}); resp.GetError() == nil {
		t.Error("a trial without an end")
	}
}

func TestOtherFirewall(t *testing.T) {
	n := newFakeNode(t)
	ports := []*agentv1.FirewallPort{{Port: 80, Protocol: tcp}, {Port: 443, Protocol: tcp}, {Port: 443, Protocol: udp}, {Port: 6000, LastPort: 6010, Protocol: udp}, {Port: 25565, Protocol: tcp}}
	n.apply(on(ports...))
	closed := func(res Result) string {
		var out []string
		for _, p := range res.Firewall.GetOtherClosed() {
			out = append(out, fmt.Sprintf("%d/%s", p.GetPort(), protocolName(p.GetProtocol())))
		}
		return strings.Join(out, " ")
	}
	n.ufw = `Status: active

To                         Action      From
--                         ------      ----
OpenSSH                    ALLOW       Anywhere
80,443/tcp                 ALLOW       Anywhere
6000:6010/udp              ALLOW       192.0.2.0/24
25565                      DENY        Anywhere
OpenSSH (v6)               ALLOW       Anywhere (v6)
`
	res := n.apply(on(ports...))
	if res.State != agentv1.ObjectState_OBJECT_STATE_READY || res.Firewall.GetOther() != "ufw" || res.Firewall.GetOn() || closed(res) != "443/udp 25565/tcp" || n.open() != "off" {
		t.Errorf("ufw: %+v, closed %s, open %s", res, closed(res), n.open())
	}
	n.units.states["firewalld.service"] = unitState{Active: "active"}
	n.ufw = "public (active)\n  target: default\n  services: cockpit dhcpv6-client ssh\n  ports: 80/tcp 443/tcp 6000-6010/udp\n  protocols: \n"
	if res = n.apply(on(ports...)); res.Firewall.GetOther() != "firewalld" || closed(res) != "443/udp 25565/tcp" {
		t.Errorf("firewalld: %+v, closed %s", res, closed(res))
	}
	// It was turned off again.
	delete(n.units.states, "firewalld.service")
	n.ufw = "Status: inactive\n"
	if res = n.apply(on(ports...)); !res.Firewall.GetOn() || n.open() == "off" {
		t.Errorf("alone again: %+v, open %s", res, n.open())
	}
}

func TestCautiousFirewall(t *testing.T) {
	cautious := func() *agentv1.FirewallSpec {
		return &agentv1.FirewallSpec{On: true, Cautious: true, Ports: []*agentv1.FirewallPort{{Port: 443, Protocol: tcp}}}
	}
	quiet := []listener{
		{protocol: tcp, port: 22, program: "systemd", known: true},
		{protocol: tcp, port: 443, program: "innkeeper-edge", uid: 990, known: true},
		{protocol: tcp, port: 8444, program: "innkeeper-core", uid: 991, known: true},
		{protocol: udp, port: 68, program: "systemd-network", known: true},
		{protocol: tcp, port: 21000, program: "node", uid: 100003, known: true},
		{protocol: tcp, port: 111, program: "rpcbind", known: true},
	}
	n := newFakeNode(t)
	n.listeners = quiet
	if res := n.apply(cautious()); res.State != agentv1.ObjectState_OBJECT_STATE_READY || !res.Firewall.GetOn() || n.open() != "22/tcp 443/tcp" {
		t.Errorf("a new node: %+v, open %s", res, n.open())
	}
	game := append(slices.Clone(quiet), listener{protocol: udp, port: 25565, program: "java", uid: 1000, known: true})
	// What comes later does not turn it off.
	n.listeners = game
	if res := n.apply(cautious()); !res.Firewall.GetOn() || n.open() == "off" {
		t.Errorf("a program came later: %+v", res)
	}

	n = newFakeNode(t)
	n.listeners = game
	res := n.apply(cautious())
	if res.Reason != reasonOthersListen || res.Firewall.GetOn() || n.open() != "off" || len(res.Firewall.GetListeners()) != 1 || res.Firewall.GetListeners()[0].GetPort() != 25565 ||
		res.Firewall.GetListeners()[0].GetProgram() != "java" {
		t.Errorf("a node with a game: %+v, open %s", res, n.open())
	}
	n.listeners = quiet
	if res := n.apply(cautious()); res.Reason != reasonOthersListen || len(res.Firewall.GetListeners()) != 0 || n.open() != "off" {
		t.Errorf("the game ended: %+v, open %s", res, n.open())
	}
	n.listeners = game
	if n.apply(on()); n.open() != "22/tcp" {
		t.Errorf("somebody chose it: open %s", n.open())
	}
}

func TestFirewallTurnedOffHere(t *testing.T) {
	n := newFakeNode(t)
	spec := on()
	n.apply(spec)
	n.write(n.f.root, firewallOffFile, "")
	n.write(n.f.root, firewallFile, firewallOff("it was turned off on the server"))
	asked := 0
	n.f.useRequeue(func(string, string) { asked++ })
	if n.f.check(t.Context()); asked != 1 {
		t.Error("the control plane is not told")
	}
	if res := n.apply(spec); res.Reason != reasonTurnedOffHere || res.Firewall.GetOn() || n.open() != "off" {
		t.Errorf("turned off here: %+v, open %s", res, n.open())
	}
	// A port that Innkeeper opens by itself does not turn it on.
	spec.Ports = []*agentv1.FirewallPort{{Port: 8444, Protocol: tcp}}
	if n.apply(spec); n.open() != "off" {
		t.Errorf("open %s", n.open())
	}
	spec.ChosenAt = timestamppb.New(time.Now().Add(time.Minute))
	if res := n.apply(spec); !res.Firewall.GetOn() || n.open() == "off" {
		t.Errorf("somebody chose it again: %+v", res)
	}
}

func TestFirewallRules(t *testing.T) {
	rules, err := firewallRules(on(
		&agentv1.FirewallPort{Port: 443, Protocol: tcp}, &agentv1.FirewallPort{Port: 6000, LastPort: 6010, Protocol: udp},
		&agentv1.FirewallPort{Port: 5432, Protocol: tcp, From: []string{"192.0.2.7", "198.51.100.77/24", "2001:db8::1", "::ffff:203.0.113.5"}},
	), []uint32{22})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"policy drop;", "ct state vmap { established : accept, related : accept, invalid : drop }", "\t\ttcp dport 22 accept\n", "\t\tudp dport 6000-6010 accept\n",
		"ip saddr { 192.0.2.7/32, 198.51.100.0/24, 203.0.113.5/32 } tcp dport 5432 accept", "ip6 saddr { 2001:db8::1/128 } tcp dport 5432 accept",
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("the rules lack %q:\n%s", want, rules)
		}
	}
	for name, p := range map[string]*agentv1.FirewallPort{
		"no port": {Protocol: tcp}, "no protocol": {Port: 1}, "too high": {Port: 65536, Protocol: tcp}, "backwards": {Port: 10, LastPort: 5, Protocol: tcp},
		"not an address": {Port: 1, Protocol: tcp, From: []string{"} accept; #"}}, "a zone": {Port: 1, Protocol: tcp, From: []string{"fe80::1%eth0"}},
	} {
		if _, err := firewallRules(on(p), nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// nftables itself takes them, if it is here.
	nft, err := exec.LookPath("nft")
	if err != nil || os.Geteuid() != 0 {
		t.Skip("nftables is not here")
	}
	file := filepath.Join(t.TempDir(), "rules.nft")
	for _, text := range []string{rules, firewallOff("a test")} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), nft, "-c", "-f", file).CombinedOutput(); err != nil { //nolint:gosec // a test's own file; -c changes nothing
			t.Errorf("nft: %v\n%s\n%s", err, out, text)
		}
	}
}

func TestReadListeners(t *testing.T) {
	root := t.TempDir()
	n := &fakeNode{T: t}
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	n.write(root, "proc/net/tcp", head+
		"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 11 1\n"+
		"   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12 1\n"+
		"   2: 0A000001:0050 0A000002:C000 01 00000000:00000000 00:00000000 00000000     0        0 13 1\n")
	n.write(root, "proc/net/tcp6", head+
		"   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 0:0 0:0 0 0 0 14 1\n"+
		"   1: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 0:0 0:0 0 0 0 15 1\n"+
		"   2: 0000000000000000FFFF00000100007F:1F91 00000000000000000000000000000000:0000 0A 0:0 0:0 0 0 0 16 1\n")
	n.write(root, "proc/net/udp", head+
		"   0: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 17 1\n"+
		"   1: 00000000:C350 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 18 1\n")
	for pid, p := range map[string]struct {
		name, uid string
		inodes    []string
	}{"100": {"nginx", "0", []string{"11", "14"}}, "101": {"nginx", "33", []string{"11"}}, "20": {"other", "0", []string{"99"}}} {
		n.write(root, "proc/"+pid+"/comm", p.name+"\n")
		n.write(root, "proc/"+pid+"/status", "Name:\tx\nUid:\t"+p.uid+"\t"+p.uid+"\t0\t0\n")
		if err := os.MkdirAll(filepath.Join(root, "proc", pid, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		for i, inode := range p.inodes {
			if err := os.Symlink("socket:["+inode+"]", filepath.Join(root, "proc", pid, "fd", fmt.Sprint(i))); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := readListeners(root)
	want := []listener{{protocol: tcp, port: 80, program: "nginx", known: true}, {protocol: udp, port: 5353}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("listeners %+v, %v, want %+v", got, err, want)
	}
	if m := got[1].message(); m.GetUser() != "" || m.GetProgram() != "" {
		t.Errorf("an unknown program: %v", m)
	}
	if m := got[0].message(); m.GetUser() != "root" {
		t.Errorf("nginx runs as %q", m.GetUser())
	}
	if _, err := readListeners("/"); err != nil {
		t.Errorf("this machine: %v", err)
	}
}
