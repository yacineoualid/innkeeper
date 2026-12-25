// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// testKey returns a new Ed25519 key as the desired state carries it.
func testKey(t *testing.T, name string) *agentv1.SshKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(ssh.MarshalAuthorizedKey(k)))
	return &agentv1.SshKey{Type: f[0], PublicKey: f[1], Name: name}
}

func TestAccountsSSH(t *testing.T) {
	a, _, sd, _ := testAccounts(t)
	fake := a.ssh.sshd.(*fakeSSHD) //nolint:forcetypeassert // testAccounts makes it
	obj := accountObj("a", "shop", 100000, 1, false)
	laptop, ci := testKey(t, "Ada's laptop"), testKey(t, "ci")
	obj.GetAccount().SshKeys = []*agentv1.SshKey{laptop, ci}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}

	// The keys, in root's file, with Innkeeper's options and their names.
	keys := filepath.Join(a.root, "etc/innkeeper/ssh/authorized_keys/shop")
	b, err := os.ReadFile(keys)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Written by innkeeper-agent (ADR-0024): the panel manages these keys.\n" +
		"restrict,pty " + laptop.GetType() + " " + laptop.GetPublicKey() + " Ada's laptop\n" +
		"restrict,pty " + ci.GetType() + " " + ci.GetPublicKey() + " ci\n"
	if string(b) != want {
		t.Errorf("keys file:\n%s\nwant:\n%s", b, want)
	}
	if fi, _ := os.Stat(keys); fi.Mode().Perm() != 0o644 {
		t.Errorf("keys file mode %v", fi.Mode())
	}
	// sshd reads the file as the user that signs in, through every folder.
	for d := filepath.Dir(keys); d != a.root; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", d, fi, err)
		}
	}
	// The drop-in for accounts, checked and sshd reloaded, once.
	conf, err := os.ReadFile(filepath.Join(a.root, sshdDropIn))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"Match Group innkeeper-accounts", "AuthorizedKeysFile /etc/innkeeper/ssh/authorized_keys/%u",
		"PasswordAuthentication no", "DisableForwarding yes", "ForceCommand " + cage.SSHCommand,
	} {
		if !strings.Contains(string(conf), "\n"+line+"\n") && !strings.Contains(string(conf), "    "+line+"\n") {
			t.Errorf("the drop-in has no %q:\n%s", line, conf)
		}
	}
	if fake.tests != 1 || fake.reloads != 1 {
		t.Errorf("sshd tested %d times, reloaded %d", fake.tests, fake.reloads)
	}
	// No user manager: its unit is masked, and systemd reloaded with the
	// limits, once.
	if target, err := os.Readlink(userManagerMask(a.root, 100000)); err != nil || target != "/dev/null" || sd.reloads != 1 {
		t.Errorf("mask %q, %v; %d reloads", target, err, sd.reloads)
	}

	// A key removed goes from the file; no keys, no file.
	obj.GetAccount().SshKeys = []*agentv1.SshKey{ci}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if b, _ := os.ReadFile(keys); strings.Contains(string(b), laptop.GetPublicKey()) || !strings.Contains(string(b), ci.GetPublicKey()) {
		t.Errorf("keys file after a removal:\n%s", b)
	}
	if fake.tests != 1 || fake.reloads != 1 || sd.reloads != 1 {
		t.Errorf("nothing else changed, but sshd tested %d, reloaded %d; systemd reloaded %d", fake.tests, fake.reloads, sd.reloads)
	}
	obj.GetAccount().SshKeys = nil
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	if _, err := os.Stat(keys); !os.IsNotExist(err) {
		t.Errorf("keys file without keys: %v", err)
	}

	// A key that is not one is refused, and nothing is written.
	obj.GetAccount().SshKeys = []*agentv1.SshKey{{Type: "ssh-ed25519", PublicKey: "AAAA", Name: "bad"}}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || r.Reason != "SshKeys" {
		t.Errorf("a bad key: %+v", r)
	}
	if _, err := os.Stat(keys); !os.IsNotExist(err) {
		t.Errorf("keys file after a bad key: %v", err)
	}

	// Settings of the server's own that win over the drop-in make every
	// account degraded, keys or not: a key planted in a home could sign in.
	obj.GetAccount().SshKeys = nil
	fake.eff["forcecommand"] = []string{"none"}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "SshOverridden" ||
		!strings.Contains(r.Message, `forcecommand is "none"`) {
		t.Errorf("forced command overridden: %+v", r)
	}
	fake.eff["forcecommand"] = strings.Fields(cage.SSHCommand)
	fake.eff["allowusers"] = []string{"admin", "deploy@10.0.0.*"}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || !strings.Contains(r.Message, "AllowUsers") {
		t.Errorf("AllowUsers without the account: %+v", r)
	}
	fake.eff["allowusers"] = []string{"admin", "sh*"}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("AllowUsers with the account: %+v", r)
	}
	delete(fake.eff, "allowusers")

	// A drop-in removed by hand comes back on the next pass.
	if err := os.Remove(filepath.Join(a.root, sshdDropIn)); err != nil {
		t.Fatal(err)
	}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY || fake.tests != 2 || fake.reloads != 2 {
		t.Errorf("after the drop-in was removed: %+v, tested %d, reloaded %d", r, fake.tests, fake.reloads)
	}

	// Removal takes the keys file and the mask.
	obj.GetAccount().SshKeys = []*agentv1.SshKey{ci}
	if r := a.Apply(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Fatalf("Apply = %+v", r)
	}
	obj.Deleted = true
	if r := a.Delete(bg, obj); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Fatalf("Delete = %+v", r)
	}
	for _, p := range []string{keys, userManagerMask(a.root, 100000)} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
}

func TestAccountsSSHProblems(t *testing.T) {
	obj := func(keys ...*agentv1.SshKey) *agentv1.DesiredObject {
		o := accountObj("a", "shop", 100000, 1, false)
		o.GetAccount().SshKeys = keys
		return o
	}

	// Without OpenSSH's server, only an account with keys has a problem.
	a, _, _, _ := testAccounts(t)
	a.ssh.sshd.(*fakeSSHD).installed = false //nolint:forcetypeassert // testAccounts makes it
	if r := a.Apply(bg, obj()); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("no sshd, no keys: %+v", r)
	}
	if r := a.Apply(bg, obj(testKey(t, "k"))); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "SshNotAvailable" {
		t.Errorf("no sshd, a key: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(a.root, sshdDropIn)); !os.IsNotExist(err) {
		t.Errorf("a drop-in without sshd: %v", err)
	}

	// Settings that fail sshd -t with the drop-in: it is taken out, and
	// tried again on the next pass.
	a, _, _, _ = testAccounts(t)
	fake := a.ssh.sshd.(*fakeSSHD) //nolint:forcetypeassert // testAccounts makes it
	fake.testErr = errors.New("/etc/ssh/sshd_config line 3: Bad configuration option: Bogus")
	if r := a.Apply(bg, obj()); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "SshNotConfigured" ||
		!strings.Contains(r.Message, "Bogus") {
		t.Errorf("sshd -t fails: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(a.root, sshdDropIn)); !os.IsNotExist(err) {
		t.Errorf("the drop-in stayed after a failed check: %v", err)
	}
	fake.testErr = nil
	if r := a.Apply(bg, obj()); r.State != agentv1.ObjectState_OBJECT_STATE_READY || fake.reloads != 1 {
		t.Errorf("after the settings are fixed: %+v, %d reloads", r, fake.reloads)
	}

	// Something that is not Innkeeper's mask, where the mask goes.
	a, _, _, _ = testAccounts(t)
	p := userManagerMask(a.root, 100000)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("[Service]\n"), 0o644); err != nil { //nolint:gosec // a test file
		t.Fatal(err)
	}
	if r := a.Apply(bg, obj()); r.State != agentv1.ObjectState_OBJECT_STATE_FAILED || !strings.Contains(r.Message, "not a link") {
		t.Errorf("a unit file where the mask goes: %+v", r)
	}
	if r := a.Delete(bg, obj()); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete = %+v", r)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("a unit file that is not Innkeeper's was removed: %v", err)
	}
}

func TestParseSSHDSettings(t *testing.T) {
	m := parseSSHDSettings([]byte("port 22\nforcecommand /usr/libexec/innkeeper/ik-cage -ssh\nallowusers admin\nallowusers deploy\n\nPasswordAuthentication no\n"))
	if got := strings.Join(m["forcecommand"], " "); got != cage.SSHCommand {
		t.Errorf("forcecommand %q", got)
	}
	if got := m["allowusers"]; len(got) != 2 || got[1] != "deploy" {
		t.Errorf("allowusers %q", got)
	}
	if got := m["passwordauthentication"]; len(got) != 1 || got[0] != "no" {
		t.Errorf("passwordauthentication %q", got)
	}
}

func TestMatchesUser(t *testing.T) {
	for _, tc := range []struct {
		patterns []string
		name     string
		want     bool
	}{
		{[]string{"shop"}, "shop", true},
		{[]string{"sh*"}, "shop", true},
		{[]string{"s?op"}, "shop", true},
		{[]string{"admin", "shopx"}, "shop", false},
		{[]string{"shop@10.0.0.1"}, "shop", false},
		{nil, "shop", false},
	} {
		if got := matchesUser(tc.patterns, tc.name); got != tc.want {
			t.Errorf("matchesUser(%q, %q) = %v", tc.patterns, tc.name, got)
		}
	}
}

func TestAccountShellIsTheCage(t *testing.T) {
	if account.Shell != cage.Path {
		t.Errorf("accounts' shell %s, the cage %s", account.Shell, cage.Path)
	}
}
