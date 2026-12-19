// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/sshkey"
)

// SSH for accounts (ADR-0024): the server's own OpenSSH, with one drop-in
// that applies to accounts only, their keys in root's files, and the cage
// as their login shell.
const (
	// sshdDropIn is read before the rest of the server's settings, so that
	// its Match block comes before any other that takes accounts: sshd
	// keeps the first value it reads.
	sshdDropIn = "/etc/ssh/sshd_config.d/00-innkeeper.conf"
	// sshKeysDir holds each account's keys file, which only root writes.
	sshKeysDir = "/etc/innkeeper/ssh/authorized_keys"
	// sshKeyOptions go before every key: no forwarding of any kind, no
	// ~/.ssh/rc, but a terminal.
	sshKeyOptions = "restrict,pty"
)

// sshdSettings are what the drop-in sets for accounts, as sshd -T names
// them for an account: the agent checks that they hold.
var sshdSettings = map[string]string{
	"authorizedkeysfile":           sshKeysDir + "/%u",
	"passwordauthentication":       "no",
	"kbdinteractiveauthentication": "no",
	"disableforwarding":            "yes",
	"permittunnel":                 "no",
	"permituserrc":                 "no",
	"forcecommand":                 cage.SSHCommand,
}

// sshdDropInContent is the drop-in for accounts.
func sshdDropInContent() []byte {
	return []byte(`# Written by innkeeper-agent (ADR-0024); changes here are overwritten.
# Innkeeper's hosting accounts only. Their keys are in root's files, they
# have no passwords and forward nothing, and every session runs in their
# cage, which is also their login shell. Nothing here applies to anyone else.
Match Group ` + account.Group + `
    AuthorizedKeysFile ` + sshdSettings["authorizedkeysfile"] + `
    AuthorizedKeysCommand none
    PubkeyAuthentication yes
    PasswordAuthentication no
    KbdInteractiveAuthentication no
    DisableForwarding yes
    PermitTunnel no
    PermitUserRC no
    MaxSessions 4
    ForceCommand ` + cage.SSHCommand + `
`)
}

// SSHD is the server's OpenSSH server; tests use a fake.
type SSHD interface {
	// Installed reports whether the server has OpenSSH's server.
	Installed() bool
	// Test checks the whole configuration (sshd -t).
	Test(ctx context.Context) error
	// Effective returns the settings that apply to a user connecting from
	// loopback (sshd -T), by their lowercase names.
	Effective(ctx context.Context, user string) (map[string][]string, error)
	// Reload makes a running sshd read its configuration again.
	Reload(ctx context.Context) error
}

// sshAccess sets up SSH for accounts.
type sshAccess struct {
	root string
	sshd SSHD

	// mu keeps two accounts' passes from writing the drop-in at once.
	mu sync.Mutex
}

func (s *sshAccess) path(p string) string { return filepath.Join(s.root, p) }

// errNoSSHD means that the server has no OpenSSH server.
var errNoSSHD = errors.New("this server has no OpenSSH server (openssh-server), so the project's keys cannot sign in")

// ensure writes the drop-in if it is not as it should be, checks the whole
// configuration with it, and reloads sshd. A configuration that fails the
// check is not left with the drop-in in it. When the drop-in is in place,
// it does nothing: check, through sshd -T, finds a configuration broken
// since.
func (s *sshAccess) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sshd.Installed() {
		return errNoSSHD
	}
	p := s.path(sshdDropIn)
	changed, err := writeIfChanged(p, sshdDropInContent())
	if err != nil || !changed {
		return err
	}
	if err := s.sshd.Test(ctx); err != nil {
		_ = os.Remove(p)
		return fmt.Errorf("the server's sshd settings do not pass sshd -t: %w", err)
	}
	if err := s.sshd.Reload(ctx); err != nil {
		return fmt.Errorf("reload sshd: %w", err)
	}
	return nil
}

// check reports what in the server's own settings keeps the drop-in from
// applying to an account, such as an earlier Match block or AllowUsers.
func (s *sshAccess) check(ctx context.Context, name string) error {
	eff, err := s.sshd.Effective(ctx, name)
	if err != nil {
		return fmt.Errorf("read sshd's settings for %s: %w", name, err)
	}
	var problems []string
	for _, k := range sortedKeys(sshdSettings) {
		vals, ok := eff[k]
		if !ok {
			continue // a setting this version of sshd does not print
		}
		if got := strings.Join(vals, " "); !strings.EqualFold(got, sshdSettings[k]) {
			problems = append(problems, fmt.Sprintf("%s is %q, not %q", k, got, sshdSettings[k]))
		}
	}
	if allow := eff["allowusers"]; len(allow) > 0 && !matchesUser(allow, name) {
		problems = append(problems, "AllowUsers does not include it")
	}
	if allow := eff["allowgroups"]; len(allow) > 0 && !matchesUser(allow, account.Group) && !matchesUser(allow, name) {
		problems = append(problems, "AllowGroups does not include "+account.Group)
	}
	if matchesUser(eff["denyusers"], name) {
		problems = append(problems, "DenyUsers includes it")
	}
	if matchesUser(eff["denygroups"], account.Group) || matchesUser(eff["denygroups"], name) {
		problems = append(problems, "DenyGroups includes it")
	}
	if len(problems) > 0 {
		return fmt.Errorf("the server's sshd settings override Innkeeper's for %s: %s", name, strings.Join(problems, "; "))
	}
	return nil
}

// matchesUser reports whether one of sshd's patterns matches name exactly
// or by its wildcards (* and ?). Patterns with a host part are left out.
func matchesUser(patterns []string, name string) bool {
	for _, p := range patterns {
		if strings.Contains(p, "@") {
			continue
		}
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// writeKeys writes an account's keys file: each key checked again, with
// Innkeeper's options and its name as the comment. No keys, no file.
func (s *sshAccess) writeKeys(name string, keys []*agentv1.SshKey) error {
	p := s.keysFile(name)
	if len(keys) == 0 {
		return s.removeKeys(name)
	}
	var b bytes.Buffer
	b.WriteString("# Written by innkeeper-agent (ADR-0024): the panel manages these keys.\n")
	for _, k := range keys {
		parsed, err := sshkey.Parse(k.GetType() + " " + k.GetPublicKey())
		if err != nil {
			return fmt.Errorf("a key of %s is not valid: %w", name, err)
		}
		if parsed.Type != k.GetType() || parsed.Blob != k.GetPublicKey() {
			return fmt.Errorf("a key of %s does not read back as it was sent", name)
		}
		comment := sshkey.CleanName(k.GetName())
		if sshkey.CheckName(comment) != nil {
			comment = "key"
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", sshKeyOptions, parsed.Type, parsed.Blob, comment)
	}
	_, err := writeIfChanged(p, b.Bytes())
	return err
}

// removeKeys removes an account's keys file.
func (s *sshAccess) removeKeys(name string) error {
	_, err := removeDropIn(s.keysFile(name))
	return err
}

func (s *sshAccess) keysFile(name string) string {
	return s.path(filepath.Join(sshKeysDir, name))
}

// userManagerMask is the link that masks an account's systemd user manager
// (ADR-0024, decision 3): logind would start one for a login, outside the
// cage.
func userManagerMask(root string, uid uint32) string {
	return filepath.Join(root, "etc/systemd/system", "user@"+strconv.FormatUint(uint64(uid), 10)+".service")
}

// maskUserManager masks an account's user manager and reports whether it
// made the link. Something else at the path is left, and reported.
func maskUserManager(root string, uid uint32) (bool, error) {
	p := userManagerMask(root, uid)
	target, err := os.Readlink(p)
	switch {
	case err == nil && target == "/dev/null":
		return false, nil
	case err == nil:
		return false, fmt.Errorf("%s links to %s, not /dev/null", p, target)
	case errors.Is(err, fs.ErrNotExist):
	default:
		return false, fmt.Errorf("%s is there and is not a link", p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // systemd's directory
		return false, err
	}
	if err := os.Symlink("/dev/null", p); err != nil {
		return false, fmt.Errorf("mask %s: %w", filepath.Base(p), err)
	}
	return true, nil
}

// unmaskUserManager removes the mask, if it is Innkeeper's, and reports
// whether it did.
func unmaskUserManager(root string, uid uint32) (bool, error) {
	p := userManagerMask(root, uid)
	if !isNullLink(p) {
		return false, nil // none, or not Innkeeper's
	}
	if err := os.Remove(p); err != nil {
		return false, err
	}
	return true, nil
}

// isNullLink reports whether p is a link to /dev/null, as systemctl mask
// makes.
func isNullLink(p string) bool {
	target, err := os.Readlink(p)
	return err == nil && target == "/dev/null"
}

// openSSH is the server's OpenSSH server, run with its own commands.
type openSSH struct{ root string }

var _ SSHD = openSSH{}

const sshdBinary = "/usr/sbin/sshd"

func (o openSSH) Installed() bool {
	_, err := os.Stat(filepath.Join(o.root, sshdBinary))
	return err == nil
}

// privsepDir is sshd's empty directory, which it checks for even for -t
// and -T. Ubuntu makes it when ssh.service starts, which with socket
// activation may not have happened yet.
func (o openSSH) privsepDir() {
	_ = os.MkdirAll(filepath.Join(o.root, "run/sshd"), 0o755) //nolint:gosec // sshd's own, world-readable
}

func (o openSSH) Test(ctx context.Context) error {
	o.privsepDir()
	return run(ctx, sshdBinary, "-t")
}

func (o openSSH) Effective(ctx context.Context, user string) (map[string][]string, error) {
	o.privsepDir()
	// The account's name was checked by accountOf: lowercase letters and
	// digits only, so nothing can be slipped into the -C list.
	cmd := exec.CommandContext(ctx, sshdBinary, "-T", "-C", "user="+user+",host=localhost,addr=127.0.0.1") //nolint:gosec // see above
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return parseSSHDSettings(out.Bytes()), nil
}

// parseSSHDSettings reads sshd -T's output: a lowercase keyword and its
// values on each line. A keyword sshd prints several times, such as
// allowusers, collects them all.
func parseSSHDSettings(b []byte) map[string][]string {
	m := map[string][]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		k := strings.ToLower(f[0])
		m[k] = append(m[k], f[1:]...)
	}
	return m
}

// Reload reloads Ubuntu's ssh.service or AlmaLinux's sshd.service, if it
// runs. With Ubuntu's socket activation it may not yet, and reads the new
// settings when it starts.
func (o openSSH) Reload(ctx context.Context) error {
	unit := "sshd.service"
	for _, dir := range []string{"usr/lib/systemd/system", "lib/systemd/system", "etc/systemd/system"} {
		if _, err := os.Stat(filepath.Join(o.root, dir, "ssh.service")); err == nil {
			unit = "ssh.service"
			break
		}
	}
	if !systemdManager(o).Running() {
		return nil // no systemd: sshd reads its settings when it starts
	}
	return run(ctx, "systemctl", "try-reload-or-restart", unit)
}
