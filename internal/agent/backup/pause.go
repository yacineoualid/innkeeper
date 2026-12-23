// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// While the second pass of a backup reads a project's files, the project's own
// programs stand still (ADR-0028, decision 4): the kernel's freezer stops all
// that runs in its slice, and nothing is lost. The backup's service does this
// as root, between the passes that run in a sandbox. The programs go on when
// the pass is done, when the service ends in any other way, and after
// pauseLimit in any case, for which systemd has a timer of its own.

// pauseLimit is how long a project stands still at most.
const pauseLimit = 10 * time.Second

// freezeLimit is how long the kernel gets to stop a project's programs. One
// that waits for a disk stops only then.
const freezeLimit = 2 * time.Second

const (
	// PauseFile says how the pause began, and lateFile that the timer ended it.
	PauseFile = "pause"
	lateFile  = "late"
)

// pause is what PauseFile has.
type pause struct {
	// Frozen says that the programs stood still, and Nothing that there were
	// none.
	Frozen  bool `json:"frozen,omitempty"`
	Nothing bool `json:"nothing,omitempty"`
}

// pauser stops a project's programs and lets them go on.
type pauser struct {
	root string
	uid  func(acct string) (string, error)
	run  func(ctx context.Context, name string, args ...string) error
	log  io.Writer
}

func newPauser(log io.Writer) *pauser {
	return &pauser{root: "/", log: log, uid: uidOf, run: func(ctx context.Context, name string, args ...string) error {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // systemd's own programs
		if err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
		}
		return nil
	}}
}

func uidOf(acct string) (string, error) {
	u, err := user.Lookup(acct)
	if err != nil {
		return "", err
	}
	n, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return "", err
	}
	return u.Uid, account.CheckUID(uint32(n)) // never a system user's slice
}

func (p *pauser) file(acct, name string) string { return filepath.Join(p.root, Dir, acct, name) }

// freezer is the file that stops all that runs in the account's slice.
func (p *pauser) freezer(acct string) (string, error) {
	if err := account.CheckName(acct); err != nil {
		return "", err
	}
	uid, err := p.uid(acct)
	if err != nil {
		return "", err
	}
	return filepath.Join(p.root, "/sys/fs/cgroup/user.slice/user-"+uid+".slice/cgroup.freeze"), nil
}

func releaseUnit(acct string) string { return "innkeeper-backup-release-" + acct }

// pause stops the account's programs. If that cannot be, they go on, and the
// backup with them.
func (p *pauser) pause(ctx context.Context, acct string) error {
	_ = os.Remove(p.file(acct, lateFile))
	freezer, err := p.freezer(acct)
	if err != nil {
		return err
	}
	state := p.freeze(ctx, acct, freezer)
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(p.file(acct, PauseFile), b, 0o600)
}

func (p *pauser) freeze(ctx context.Context, acct, freezer string) pause {
	if _, err := os.Stat(freezer); errors.Is(err, fs.ErrNotExist) {
		return pause{Nothing: true} // no slice, no programs
	}
	unit := releaseUnit(acct)
	_ = p.run(ctx, "/usr/bin/systemctl", "stop", unit+".timer") // one that is left
	if err := p.run(ctx, "/usr/bin/systemd-run", "--quiet", "--collect", "--unit="+unit,
		"--description=Innkeeper: "+acct+" goes on, whether or not its backup is done",
		"--on-active="+strconv.Itoa(int(pauseLimit.Seconds())), "--timer-property=AccuracySec=100ms",
		"/usr/bin/innkeeperd", "backup", "release", acct); err != nil {
		fmt.Fprintln(p.log, "the project is not paused, as nothing would end that:", err)
		return pause{}
	}
	if err := os.WriteFile(freezer, []byte("1"), 0); err != nil {
		fmt.Fprintln(p.log, "the project cannot be paused:", err)
		return pause{}
	}
	for end := time.Now().Add(freezeLimit); ; time.Sleep(5 * time.Millisecond) {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(freezer), "cgroup.events"))
		if err == nil && strings.Contains("\n"+string(b), "\nfrozen 1\n") {
			return pause{Frozen: true}
		}
		if err != nil || time.Now().After(end) {
			_ = os.WriteFile(freezer, []byte("0"), 0)
			fmt.Fprintln(p.log, "the project's programs did not stand still in time")
			return pause{}
		}
	}
}

// resume lets the account's programs go on. late is the timer's: the backup is
// still at it.
func (p *pauser) resume(ctx context.Context, acct string, late bool) error {
	freezer, err := p.freezer(acct)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(freezer) //nolint:gosec // the kernel's
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && strings.TrimSpace(string(b)) == "1" {
		if late {
			err = os.WriteFile(p.file(acct, lateFile), nil, 0o600)
		}
		err = errors.Join(err, os.WriteFile(freezer, []byte("0"), 0))
	}
	if !late {
		_ = p.run(ctx, "/usr/bin/systemctl", "stop", releaseUnit(acct)+".timer")
	}
	return err
}

// atRest reports whether the account's programs stood still for all of the
// second pass, or there were none.
func (p *pauser) atRest(acct string) bool {
	b, err := os.ReadFile(p.file(acct, PauseFile))
	if err != nil {
		return false
	}
	var st pause
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	_, err = os.Stat(p.file(acct, lateFile))
	return errors.Is(err, fs.ErrNotExist) && (st.Frozen || st.Nothing)
}
