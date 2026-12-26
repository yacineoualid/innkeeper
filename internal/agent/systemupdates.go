// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"
)

const (
	// systemLookEvery is how often the agent asks the system for its updates, and
	// systemLookFirst how long after its start.
	systemLookEvery = 24 * time.Hour
	systemLookFirst = 2 * time.Minute
	systemLookAgain = time.Hour
	systemLookFor   = 5 * time.Minute
)

// SystemUpdates is how it is with updates of the operating system (ADR-0041, decision 13).
type SystemUpdates struct {
	LookedAt time.Time `json:"looked_at"`
	Waiting  uint32    `json:"waiting"`
	Security uint32    `json:"security"`
	// ByThemselves says that the system installs those that close holes by itself.
	ByThemselves bool `json:"by_themselves"`
	RestartWaits bool `json:"restart_waits"`
}

// systemLooks asks the system for its updates once a day.
type systemLooks struct {
	root fs.FS
	// readLink is where a link of the root leads.
	readLink func(name string) (string, error)
	// output runs a command and returns what it says, with its exit code.
	output func(ctx context.Context, name string, args ...string) (string, int, error)
	now    func() time.Time

	mu    sync.Mutex
	found *SystemUpdates
}

func newSystemLooks() *systemLooks {
	return &systemLooks{
		root: os.DirFS("/"), readLink: func(name string) (string, error) { return os.Readlink("/" + name) }, now: time.Now,
		output: func(ctx context.Context, name string, args ...string) (string, int, error) {
			cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the commands of this file
			cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8", "DEBIAN_FRONTEND=noninteractive")
			out, err := cmd.Output()
			if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() > 0 {
				return string(out), exit.ExitCode(), nil
			}
			return string(out), 0, err
		},
	}
}

func (s *systemLooks) last() *SystemUpdates {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.found
}

func (s *systemLooks) run(ctx context.Context) {
	wait := systemLookFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = systemLookEvery
		u := s.look(ctx)
		if u == nil {
			wait = systemLookAgain
			continue
		}
		s.mu.Lock()
		s.found = u
		s.mu.Unlock()
	}
}

// look asks the system; nil if it does not say.
func (s *systemLooks) look(ctx context.Context) *SystemUpdates {
	ctx, cancel := context.WithTimeout(ctx, systemLookFor)
	defer cancel()
	b, err := fs.ReadFile(s.root, "etc/os-release")
	if err != nil {
		return nil
	}
	u := &SystemUpdates{LookedAt: s.now().UTC().Truncate(time.Second)}
	if parseOSRelease(string(b)).ID == "ubuntu" {
		return s.lookAtUbuntu(ctx, u)
	}
	return s.lookAtAlma(ctx, u)
}

func (s *systemLooks) lookAtUbuntu(ctx context.Context, u *SystemUpdates) *SystemUpdates {
	// A dry run needs no lock and changes nothing. The system itself keeps the lists new.
	out, code, err := s.output(ctx, "apt-get", "-s", "-o", "Debug::NoLocking=1", "-o", "APT::Get::Show-User-Simulation-Note=0", "dist-upgrade")
	if err != nil || code != 0 {
		return nil
	}
	for l := range strings.Lines(out) {
		if f := strings.Fields(l); len(f) < 3 || f[0] != "Inst" || !strings.HasPrefix(f[2], "[") {
			continue // what comes along new, and has no old version, is no update
		}
		u.Waiting++
		if strings.Contains(l, "-security") {
			u.Security++
		}
	}
	out, code, err = s.output(ctx, "apt-config", "dump", "APT::Periodic")
	if err != nil || code != 0 {
		return nil
	}
	set := map[string]string{}
	for l := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSuffix(strings.TrimSpace(l), ";"), " "); ok {
			set[k] = strings.Trim(v, `"`)
		}
	}
	on := func(k string) bool { v := set["APT::Periodic::"+k]; return v != "" && v != "0" }
	_, missing := fs.Stat(s.root, "usr/bin/unattended-upgrade")
	u.ByThemselves = missing == nil && on("Unattended-Upgrade") && (set["APT::Periodic::Enable"] == "" || on("Enable"))
	if _, err := fs.Stat(s.root, "run/reboot-required"); err == nil {
		u.RestartWaits = true
	} else if to, err := s.readLink("boot/vmlinuz"); err == nil {
		// Without the package that writes this file, the newest kernel tells.
		running, _ := fs.ReadFile(s.root, "proc/sys/kernel/osrelease")
		newest := strings.TrimPrefix(path.Base(to), "vmlinuz-")
		u.RestartWaits = newest != "" && len(running) > 0 && newest != strings.TrimSpace(string(running))
	}
	return u
}

func (s *systemLooks) lookAtAlma(ctx context.Context, u *SystemUpdates) *SystemUpdates {
	// 100 says that there are some.
	out, code, err := s.output(ctx, "dnf", "-q", "check-update")
	if err != nil || code != 0 && code != 100 {
		return nil
	}
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "Obsoleting") {
			break
		}
		if name, _, ok := strings.Cut(l, " "); ok && strings.Contains(name, ".") {
			u.Waiting++
		}
	}
	out, code, err = s.output(ctx, "dnf", "-q", "updateinfo", "list", "--updates", "--security")
	if err != nil || code != 0 {
		return nil
	}
	packages := map[string]bool{}
	for l := range strings.Lines(out) {
		if f := strings.Fields(l); len(f) == 3 && strings.Contains(f[1], "Sec.") {
			packages[f[2]] = true
		}
	}
	u.Security = min(uint32(min(len(packages), 1<<20)), u.Waiting) //nolint:gosec // capped
	u.ByThemselves = s.dnfInstalls(ctx)
	if _, code, err = s.output(ctx, "dnf", "-q", "needs-restarting", "-r"); err == nil {
		u.RestartWaits = code == 1
	}
	return u
}

// dnfInstalls says whether dnf-automatic runs, and installs what it finds.
func (s *systemLooks) dnfInstalls(ctx context.Context) bool {
	if out, _, err := s.output(ctx, "systemctl", "is-enabled", "dnf-automatic-install.timer"); err == nil && strings.TrimSpace(out) == "enabled" {
		return true
	}
	if out, _, err := s.output(ctx, "systemctl", "is-enabled", "dnf-automatic.timer"); err != nil || strings.TrimSpace(out) != "enabled" {
		return false
	}
	b, err := fs.ReadFile(s.root, "etc/dnf/automatic.conf")
	if err != nil {
		return false
	}
	for lines := bufio.NewScanner(bytes.NewReader(b)); lines.Scan(); {
		if k, v, ok := strings.Cut(lines.Text(), "="); ok && strings.TrimSpace(k) == "apply_updates" {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "yes", "true", "1", "on":
				return true
			}
		}
	}
	return false
}
