// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// Projects are promised more memory together than a server has, as few use all
// of theirs. When they do, the kernel ends the largest program that it finds,
// which was the database that all of them need. So all projects together have a
// limit too, on the slice that has theirs, and then the kernel looks among
// their own programs (ADR-0035, decision 10).

const (
	// The memory that projects cannot have: a quarter of the server's, between
	// these two, and never more than half.
	minReserve = 1 << 30
	maxReserve = 8 << 30
)

// forProjects is how much of a server's memory all projects may use together.
func forProjects(total uint64) uint64 {
	return total - min(max(total/4, minReserve), maxReserve, total/2)
}

// reserveFile holds the limit on all projects' slices together.
func (a *accounts) reserveFile() string {
	return a.path("etc/systemd/system/user.slice.d/50-innkeeper.conf")
}

// ensureReserve writes that limit, for the memory that the server has now, and
// reports whether systemd has to read it.
func (a *accounts) ensureReserve() (bool, error) {
	b, err := os.ReadFile(a.path("proc/meminfo"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // nothing is known, so nothing is limited
	}
	if err != nil {
		return false, fmt.Errorf("read how much memory the server has: %w", err)
	}
	total := parseMemTotal(string(b))
	if total == 0 {
		return false, nil
	}
	return writeIfChanged(a.reserveFile(), []byte(fmt.Sprintf(`# Managed by Innkeeper: changes here are overwritten.
# All projects together, so that the databases and the web servers keep some.
[Slice]
MemoryMax=%d
`, forProjects(total))))
}

// dropReserve removes the limit if no other account is left on the server than
// the one that goes, and reports whether systemd has to know.
func (a *accounts) dropReserve(name string) (bool, error) {
	if a.objects == nil {
		return false, nil
	}
	for _, o := range a.objects(account.Kind) {
		if !o.GetDeleted() && o.GetAccount().GetName() != name {
			return false, nil
		}
	}
	removed, err := removeDropIn(a.reserveFile())
	if err != nil {
		return false, err
	}
	_ = os.Remove(filepath.Dir(a.reserveFile())) // only if nothing else is in it
	return removed, nil
}
