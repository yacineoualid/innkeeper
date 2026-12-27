// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

const (
	// FirewallKind is the kind of the firewall's object, whose ID is the node's.
	FirewallKind = "firewall"
	// FirewallUnit loads the firewall's rules at boot.
	FirewallUnit = "innkeeper-firewall.service"

	firewallTable = "innkeeper-firewall"
	// firewallFile has the rules that are kept, or none if it is off.
	firewallFile = "/etc/innkeeper/firewall.nft"
	// firewallOffFile is there after the firewall was turned off on the node.
	firewallOffFile = "/etc/innkeeper/firewall.off"
	// firewallTrialFile has rules that are being tried. It is gone after a
	// start of the node, as they are.
	firewallTrialFile = "/run/innkeeper-firewall-trial.nft"
	// firewallUndo is the timer that goes back from them. systemd has it, so
	// it does not need the agent.
	firewallUndo = "innkeeper-firewall-undo"

	// firewallCheckEvery is how often the agent looks whether the rules are
	// still loaded, and which port sshd is on.
	firewallCheckEvery = 30 * time.Second
)

// firewall closes the node to the outside but for some ports (ADR-0029,
// decisions 9 to 11).
type firewall struct {
	root  string
	units unitManager
	log   *slog.Logger
	run   func(ctx context.Context, name string, args ...string) error
	out   func(ctx context.Context, name string, args ...string) (string, error)
	// listeners are the programs that can be reached from outside.
	listeners func() ([]listener, error)
	requeue   func(kind, id string)
	// insideChanged is told that customers' projects may reach something else inside, as their
	// rules are others; nil for nothing.
	insideChanged func(ctx context.Context) error

	// mu keeps a trial and a new spec apart.
	mu sync.Mutex
	// ssh are the ports as the last rules had them, for the object id, and on
	// is whether these were on.
	ssh []uint32
	id  string
	on  bool
}

func newFirewall() *firewall {
	return &firewall{
		units: systemctlUnits{}, log: slog.Default(), run: run, out: output,
		listeners: func() ([]listener, error) { return readListeners("/") },
	}
}

func (f *firewall) useRequeue(requeue func(kind, id string)) { f.requeue = requeue }

func (f *firewall) path(p string) string { return filepath.Join(f.root, p) }

// The reasons of a firewall that is not as its spec says.
const (
	reasonOthersListen  = "OthersListen"
	reasonTurnedOffHere = "TurnedOffHere"
	reasonNoSSHPort     = "NoSSHPort"
)

// Apply keeps the rules of the spec, now and after each start of the node.
func (f *firewall) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetFirewall()
	if spec == nil {
		return failed("BadSpec", "the object has no firewall spec")
	}
	// This holds whether the firewall is on or not.
	if f.insideChanged != nil {
		if err := f.insideChanged(ctx); err != nil {
			return failed("SystemError", err.Error())
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ssh, passwords, err := f.sshd(ctx)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	f.ssh, f.id = ssh, obj.GetId()
	report := &agentv1.FirewallReport{SshPorts: ssh, SshPasswords: passwords}
	with := func(r Result) Result {
		r.Firewall = report
		return r
	}

	rules, result := firewallOff("it is turned off"), ready()
	other, err := f.other(ctx)
	switch {
	case err != nil:
		return failed("SystemError", err.Error())
	case other != "":
		report.Other = other
		if report.OtherClosed, err = f.closedByOther(ctx, other, append(sshRules(ssh), spec.GetPorts()...)); err != nil {
			return with(failed("SystemError", err.Error()))
		}
		rules = firewallOff("the node has " + other)
	case !spec.GetOn():
	case f.turnedOffHere(spec):
		result = degraded(reasonTurnedOffHere, "somebody turned the firewall off on the server with innkeeperd firewall off")
	case len(ssh) == 0 && f.has("/usr/sbin/sshd"):
		return with(failed(reasonNoSSHPort, "the port that sshd listens on could not be found, and a firewall would close it"))
	default:
		if rules, err = firewallRules(spec, ssh); err != nil {
			return with(failed("BadSpec", err.Error()))
		}
		if !spec.GetCautious() {
			break
		}
		stay, err := f.staysOff(spec, ssh)
		if err != nil {
			return with(failed("SystemError", err.Error()))
		}
		if len(stay) > 0 {
			rules = firewallOff(cautiousOff)
			for _, l := range stay {
				if l.port != 0 {
					report.Listeners = append(report.Listeners, l.message())
				}
			}
			result = degraded(reasonOthersListen, "programs on the server can be reached from outside, which the firewall would close")
		}
	}
	report.On = strings.Contains(rules, "policy drop")
	f.on = report.GetOn()
	if err := f.keep(ctx, rules); err != nil {
		return with(failed("SystemError", err.Error()))
	}
	return with(result)
}

// cautiousOff is why a cautious firewall is off. That stays so, whatever listens
// later.
const cautiousOff = "programs that it would close could be reached from outside"

// staysOff returns the programs that keep a cautious firewall off. Once it is
// on, nothing turns it off again.
func (f *firewall) staysOff(spec *agentv1.FirewallSpec, ssh []uint32) ([]listener, error) {
	old, err := os.ReadFile(f.path(firewallFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil && strings.Contains(string(old), "policy drop") {
		return nil, nil
	}
	all, err := f.listeners()
	if err != nil {
		return nil, err
	}
	var out []listener
	for _, l := range all {
		if !harmless(l) && !opens(append(sshRules(ssh), spec.GetPorts()...), l.protocol, l.port) {
			out = append(out, l)
		}
	}
	if len(out) == 0 && strings.Contains(string(old), cautiousOff) {
		// They are gone now. To close the node one day because of that, long
		// after somebody saw it open, would be a surprise.
		out = append(out, listener{})
	}
	return out, nil
}

// harmless says that nobody misses a program when it cannot be reached from
// outside: parts of Innkeeper, which opens its ports by itself, programs of the
// projects, and services that only ask others or serve a local network.
func harmless(l listener) bool {
	if l.uid >= account.MinUID && l.uid <= account.MaxUID || strings.HasPrefix(l.program, "innkeeper") {
		return true
	}
	if l.protocol == firewallv1.Protocol_PROTOCOL_UDP {
		// DHCP, NTP, mDNS, LLMNR and rpcbind.
		return slices.Contains([]uint32{68, 111, 123, 546, 5353, 5355}, l.port)
	}
	return l.port == 111 || l.port == 5355
}

// keep writes the rules and has them loaded, unless they are, or others are
// being tried and these are not new.
func (f *firewall) keep(ctx context.Context, rules string) error {
	if !f.has(nftProgram) {
		if !strings.Contains(rules, "policy drop") {
			return nil
		}
		return errors.New("nftables is not installed: install the nftables package")
	}
	changed, err := writeIfChanged(f.path(firewallFile), []byte(rules))
	if err != nil {
		return err
	}
	unitChanged, err := writeIfChanged(f.path(filepath.Join(unitDir, FirewallUnit)), []byte(firewallUnit))
	if err != nil {
		return err
	}
	link := f.path(filepath.Join(unitDir, "multi-user.target.wants", FirewallUnit))
	if _, err := os.Lstat(link); err != nil {
		if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(unitDir, FirewallUnit), link); err != nil {
			return err
		}
		unitChanged = true
	}
	if unitChanged {
		if err := f.units.Systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	trying := f.trying(ctx)
	if !changed && !unitChanged && (trying || f.loaded(ctx) == strings.Contains(rules, "policy drop")) {
		return nil
	}
	if trying {
		_ = f.units.Systemctl(ctx, "stop", firewallUndo+".timer")
	}
	return f.units.Systemctl(ctx, "reload-or-restart", FirewallUnit)
}

// trying reports whether other rules are being tried.
func (f *firewall) trying(ctx context.Context) bool {
	st, err := f.units.State(ctx, firewallUndo+".timer")
	return err == nil && st.Active == "active"
}

func (f *firewall) loaded(ctx context.Context) bool {
	_, err := f.out(ctx, nftProgram, "list", "table", "inet", firewallTable)
	return err == nil
}

func (f *firewall) has(p string) bool {
	_, err := os.Stat(f.path(p))
	return err == nil
}

// turnedOffHere reports whether the firewall was turned off on the node since
// somebody last chose something.
func (f *firewall) turnedOffHere(spec *agentv1.FirewallSpec) bool {
	fi, err := os.Stat(f.path(firewallOffFile))
	return err == nil && !spec.GetChosenAt().AsTime().After(fi.ModTime())
}

// Delete takes the firewall off the node.
func (f *firewall) Delete(ctx context.Context, _ *agentv1.DesiredObject) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.keep(ctx, firewallOff("Innkeeper does not keep it any longer")); err != nil {
		return failed("SystemError", err.Error())
	}
	return deleted()
}

// answer tries other rules for a while, ends that, and lists listeners.
func (f *firewall) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	fail := func(err error) (*agentv1.AgentResponse, bool) {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error()), true
	}
	switch {
	case req.GetTryFirewall() != nil:
		if err := f.try(ctx, req.GetTryFirewall()); err != nil {
			return fail(err)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_TryFirewall{TryFirewall: &agentv1.TryFirewallResponse{}}}, true
	case req.GetEndFirewallTrial() != nil:
		f.mu.Lock()
		defer f.mu.Unlock()
		if err := f.back(ctx); err != nil {
			return fail(err)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EndFirewallTrial{EndFirewallTrial: &agentv1.EndFirewallTrialResponse{}}}, true
	case req.GetReadListeners() != nil:
		list, err := f.listeners()
		if err != nil {
			return fail(err)
		}
		out := &agentv1.ReadListenersResponse{}
		for _, l := range list {
			out.Listeners = append(out.Listeners, l.message())
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadListeners{ReadListeners: out}}, true
	}
	return nil, false
}

// back loads the rules that are kept, and ends a trial.
func (f *firewall) back(ctx context.Context) error {
	_ = f.units.Systemctl(ctx, "stop", firewallUndo+".timer")
	return f.run(ctx, nftProgram, "-f", firewallFile)
}

func (f *firewall) try(ctx context.Context, req *agentv1.TryFirewallRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	after := req.GetBackAfter().AsDuration()
	if after < 10*time.Second || after > time.Hour {
		return errors.New("a trial takes from 10 seconds to an hour")
	}
	if other, err := f.other(ctx); err != nil {
		return err
	} else if other != "" {
		return fmt.Errorf("the server's firewall is %s, so Innkeeper leaves it alone", other)
	}
	if !f.has(nftProgram) {
		return errors.New("nftables is not installed on the server: install the nftables package")
	}
	ssh, err := f.sshPorts(ctx)
	if err != nil {
		return err
	}
	if len(ssh) == 0 && f.has("/usr/sbin/sshd") {
		return errors.New("the port that sshd listens on could not be found, and a firewall would close it")
	}
	rules := firewallOff("it is turned off")
	if req.GetSpec().GetOn() {
		if rules, err = firewallRules(req.GetSpec(), ssh); err != nil {
			return err
		}
	}
	// What to go back to.
	if !f.has(firewallFile) {
		if err := sysfile.Write(f.path(firewallFile), []byte(firewallOff("nobody turned it on yet")), 0o644); err != nil {
			return err
		}
	}
	if err := sysfile.Write(f.path(firewallTrialFile), []byte(rules), 0o600); err != nil {
		return err
	}
	if err := f.run(ctx, nftProgram, "-c", "-f", firewallTrialFile); err != nil {
		return fmt.Errorf("nftables refuses the rules: %w", err)
	}
	// The way back is there before the rules are.
	_ = f.units.Systemctl(ctx, "stop", firewallUndo+".timer")
	if err := f.run(ctx, "systemd-run", "--quiet", "--collect", "--unit="+firewallUndo, "--description=Innkeeper: go back to the firewall that was kept",
		"--on-active="+strconv.Itoa(int(after.Seconds())), "--timer-property=AccuracySec=1s", nftProgram, "-f", firewallFile); err != nil {
		return fmt.Errorf("the way back could not be prepared, so nothing was changed: %w", err)
	}
	if err := f.run(ctx, nftProgram, "-f", firewallTrialFile); err != nil {
		return errors.Join(err, f.back(ctx))
	}
	return nil
}

// background loads the rules again if they are gone, as when nftables's own
// service empties the rule set, and has the object applied again when sshd is on
// another port.
func (f *firewall) background(ctx context.Context) {
	for {
		if sleep(ctx, firewallCheckEvery); ctx.Err() != nil {
			return
		}
		f.check(ctx)
	}
}

func (f *firewall) check(ctx context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := os.ReadFile(f.path(firewallFile))
	if f.id == "" || err != nil || f.trying(ctx) {
		return
	}
	if !strings.Contains(string(b), "policy drop") {
		// Somebody turned it off here: the control plane should know.
		if f.on && f.requeue != nil {
			f.requeue(FirewallKind, f.id)
		}
		return
	}
	if !f.loaded(ctx) {
		f.log.Warn("the firewall's rules were gone; loading them again")
		if err := f.units.Systemctl(ctx, "reload-or-restart", FirewallUnit); err != nil {
			f.log.Error("cannot load the firewall's rules", "error", err)
		}
	}
	if ssh, err := f.sshPorts(ctx); err == nil && !slices.Equal(ssh, f.ssh) && f.requeue != nil {
		f.requeue(FirewallKind, f.id)
	}
}

func (f *firewall) sshPorts(ctx context.Context) ([]uint32, error) {
	ports, _, err := f.sshd(ctx)
	return ports, err
}

// sshd returns the ports of sshd, those of its settings, of its socket, and
// those that it listens on, and whether it takes passwords.
func (f *firewall) sshd(ctx context.Context) (ports []uint32, passwords bool, err error) {
	var out []uint32
	add := func(s string) {
		if n, err := strconv.ParseUint(s, 10, 16); err == nil && n > 0 {
			out = append(out, uint32(n))
		}
	}
	if f.has("/usr/sbin/sshd") {
		if s, err := f.out(ctx, "/usr/sbin/sshd", "-T"); err == nil {
			for line := range strings.Lines(s) {
				line = strings.TrimSpace(line)
				if p, ok := strings.CutPrefix(line, "port "); ok {
					add(p)
				}
				passwords = passwords || line == "passwordauthentication yes" || line == "kbdinteractiveauthentication yes"
			}
		} else {
			add(strconv.FormatUint(uint64(sshPort(os.DirFS(f.path("/")))), 10))
		}
		// Ubuntu's systemd listens for sshd: "0.0.0.0:22 (Stream)".
		if s, err := f.out(ctx, "systemctl", "show", "--property=ActiveState,Listen", "ssh.socket"); err == nil && strings.Contains(s, "ActiveState=active") {
			for _, w := range strings.Fields(strings.ReplaceAll(s, "Listen=", " ")) {
				if i := strings.LastIndexByte(w, ':'); i >= 0 {
					add(w[i+1:])
				} else {
					add(w)
				}
			}
		}
	}
	list, err := f.listeners()
	if err != nil {
		return nil, false, err
	}
	for _, l := range list {
		if l.program == "sshd" && l.uid == 0 {
			out = append(out, l.port)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), passwords, nil
}

func sshRules(ports []uint32) []*agentv1.FirewallPort {
	var out []*agentv1.FirewallPort
	for _, p := range ports {
		out = append(out, &agentv1.FirewallPort{Port: p, Protocol: firewallv1.Protocol_PROTOCOL_TCP})
	}
	return out
}

// opens reports whether one of some ports is open to everyone or somebody.
func opens(ports []*agentv1.FirewallPort, protocol firewallv1.Protocol, port uint32) bool {
	return slices.ContainsFunc(ports, func(p *agentv1.FirewallPort) bool {
		return p.GetProtocol() == protocol && p.GetPort() <= port && port <= max(p.GetPort(), p.GetLastPort())
	})
}

// other returns the firewall that runs on the node besides, or empty.
func (f *firewall) other(ctx context.Context) (string, error) {
	st, err := f.units.State(ctx, "firewalld.service")
	if err != nil {
		return "", err
	}
	if st.Active == "active" || st.Active == "activating" || st.Active == "reloading" {
		return "firewalld", nil
	}
	if f.has("/usr/sbin/ufw") {
		s, err := f.out(ctx, "/usr/sbin/ufw", "status")
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(s, "Status: active") {
			return "ufw", nil
		}
	}
	return "", nil
}

// services are the names that firewalld and ufw may open a port by.
var firewallServices = map[string][]string{
	"22/tcp": {"ssh", "OpenSSH"}, "80/tcp": {"http"}, "443/tcp": {"https"}, "443/udp": {"http3"},
}

// closedByOther returns the ports that another firewall does not open.
func (f *firewall) closedByOther(ctx context.Context, other string, ports []*agentv1.FirewallPort) ([]*agentv1.FirewallPort, error) {
	open := map[string]bool{}
	args := []string{"/usr/bin/firewall-cmd", "--list-all"}
	if other == "ufw" {
		args = []string{"/usr/sbin/ufw", "status"}
	}
	s, err := f.out(ctx, args[0], args[1:]...)
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(s) {
		if other == "ufw" {
			// "80,443/tcp   ALLOW   Anywhere": with a source, it is open to that.
			what, _, ok := strings.Cut(line, "ALLOW")
			if !ok {
				continue
			}
			what = strings.TrimSpace(strings.Replace(what, "(v6)", "", 1))
			list, protocol, _ := strings.Cut(what, "/")
			for _, p := range strings.Split(list, ",") {
				if protocol != "" {
					open[p+"/"+protocol] = true
				} else {
					open[p], open[p+"/tcp"], open[p+"/udp"] = true, true, true
				}
			}
			continue
		}
		if name, list, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && (name == "ports" || name == "services") {
			for _, p := range strings.Fields(list) {
				open[p] = true
			}
		}
	}
	var out []*agentv1.FirewallPort
	for _, p := range ports {
		name := strconv.FormatUint(uint64(p.GetPort()), 10)
		if p.GetLastPort() > p.GetPort() {
			name += map[string]string{"ufw": ":", "firewalld": "-"}[other] + strconv.FormatUint(uint64(p.GetLastPort()), 10)
		}
		name += "/" + protocolName(p.GetProtocol())
		if !open[name] && !slices.ContainsFunc(firewallServices[name], func(s string) bool { return open[s] }) {
			out = append(out, p)
		}
	}
	return out, nil
}

func protocolName(p firewallv1.Protocol) string {
	if p == firewallv1.Protocol_PROTOCOL_UDP {
		return "udp"
	}
	return "tcp"
}

const firewallHeader = `#!/usr/sbin/nft -f
# Written by innkeeper-agent (ADR-0029): what can be reached from outside.
# Change it in the console. "innkeeperd firewall off" turns it off.
`

// firewallOff is the rules file of a firewall that is off, with the reason.
func firewallOff(why string) string {
	return firewallHeader + "# Off: " + why + ".\ntable inet " + firewallTable + "\ndelete table inet " + firewallTable + "\n"
}

// firewallRules writes the rules of a firewall that is on. Whatever is not
// open is dropped, but for answers to what the node itself began.
func firewallRules(spec *agentv1.FirewallSpec, ssh []uint32) (string, error) {
	var open strings.Builder
	all := map[string][]string{} // by protocol, for everyone
	for _, p := range append(sshRules(ssh), spec.GetPorts()...) {
		if p.GetPort() == 0 || p.GetPort() > 65535 || p.GetLastPort() > 65535 || p.GetLastPort() != 0 && p.GetLastPort() < p.GetPort() ||
			p.GetProtocol() == firewallv1.Protocol_PROTOCOL_UNSPECIFIED {
			return "", fmt.Errorf("%d-%d is not a port", p.GetPort(), p.GetLastPort())
		}
		port, name := strconv.FormatUint(uint64(p.GetPort()), 10), protocolName(p.GetProtocol())
		if p.GetLastPort() > p.GetPort() {
			port += "-" + strconv.FormatUint(uint64(p.GetLastPort()), 10)
		}
		if len(p.GetFrom()) == 0 {
			all[name] = append(all[name], port)
			continue
		}
		var v4, v6 []string
		for _, s := range p.GetFrom() {
			a, err := parseSource(s)
			if err != nil {
				return "", err
			}
			if a.Addr().Is4() {
				v4 = append(v4, a.String())
			} else {
				v6 = append(v6, a.String())
			}
		}
		if len(v4) > 0 {
			fmt.Fprintf(&open, "\t\tip saddr { %s } %s dport %s accept\n", strings.Join(v4, ", "), name, port)
		}
		if len(v6) > 0 {
			fmt.Fprintf(&open, "\t\tip6 saddr { %s } %s dport %s accept\n", strings.Join(v6, ", "), name, port)
		}
	}
	everyone := ""
	for _, name := range []string{"tcp", "udp"} {
		// auto-merge is not for anonymous sets, so none may be in two ranges.
		for _, port := range slices.Compact(slices.Sorted(slices.Values(all[name]))) {
			everyone += "\t\t" + name + " dport " + port + " accept\n"
		}
	}
	return firewallHeader + fmt.Sprintf(`table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain input {
		type filter hook input priority filter + 10; policy drop;
		ct state vmap { established : accept, related : accept, invalid : drop }
		iifname "lo" accept
		icmp type echo-request limit rate 20/second accept
		icmpv6 type echo-request limit rate 20/second accept
		icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-solicit, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert, nd-redirect } accept
		udp sport 67 udp dport 68 accept
		ip6 saddr fe80::/10 udp dport 546 accept
%[2]s%[3]s	}
}
`, firewallTable, everyone, open.String()), nil
}

// parseSource reads an address or a network, as nftables takes them.
func parseSource(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or a network", s)
	}
	return p.Masked(), nil
}

// firewallUnit loads the rules before the network is up. Reloading replaces the
// whole table as one change.
const firewallUnit = `# Written by innkeeper-agent (ADR-0029).
[Unit]
Description=Innkeeper: what can be reached from outside
DefaultDependencies=no
Conflicts=shutdown.target
Before=network-pre.target shutdown.target
Wants=network-pre.target
After=nftables.service local-fs.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + nftProgram + ` -f ` + firewallFile + `
ExecReload=` + nftProgram + ` -f ` + firewallFile + `

[Install]
WantedBy=multi-user.target
`

// TurnFirewallOff turns the firewall off on this node, for somebody who cannot
// reach the console. It stays off until somebody chooses anew there.
func TurnFirewallOff(ctx context.Context) error {
	f := newFirewall()
	if err := sysfile.Write(firewallOffFile, []byte("Turned off with innkeeperd firewall off.\n"), 0o644); err != nil {
		return err
	}
	if err := sysfile.Write(firewallFile, []byte(firewallOff("it was turned off on the server")), 0o644); err != nil {
		return err
	}
	if !f.has(nftProgram) {
		return nil
	}
	return f.back(ctx)
}
