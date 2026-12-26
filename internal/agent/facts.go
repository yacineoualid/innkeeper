// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"fmt"
	"io/fs"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/powerdns"
	"github.com/yacineoualid/innkeeper/internal/webfs"
)

// Facts describe a node. The agent reports them to the control plane, and
// the installer uses them for its preflight checks.
type Facts struct {
	Hostname          string    `json:"hostname"`
	OS                OSRelease `json:"os"`
	Kernel            string    `json:"kernel"`
	Arch              string    `json:"arch"`
	CPUs              int       `json:"cpus"`
	MemoryBytes       uint64    `json:"memory_bytes"`
	CgroupV2          bool      `json:"cgroup_v2"`
	CgroupControllers []string  `json:"cgroup_controllers,omitempty"`
	// SSHHostKeys are the SSH host keys' fingerprints, such as
	// "ED25519 SHA256:…", and SSHPort sshd's port (ADR-0024).
	SSHHostKeys []string `json:"ssh_host_keys,omitempty"`
	SSHPort     uint32   `json:"ssh_port,omitempty"`
	// Addresses are the node's own that others can reach.
	Addresses []string `json:"addresses,omitempty"`
	// Updates is how it is with updates of the system; nil until the agent
	// looked.
	Updates *SystemUpdates `json:"updates,omitempty"`
	// Supported is true when the node meets every requirement; Problems
	// says what is missing otherwise.
	Supported bool     `json:"supported"`
	Problems  []string `json:"problems,omitempty"`
}

// OSRelease holds the fields of /etc/os-release that Innkeeper uses.
type OSRelease struct {
	ID         string   `json:"id"`
	IDLike     []string `json:"id_like,omitempty"`
	VersionID  string   `json:"version_id"`
	PrettyName string   `json:"pretty_name"`
	// VersionCodename names the release, such as noble; Ubuntu's package
	// repositories are named after it.
	VersionCodename string `json:"version_codename,omitempty"`
}

// requiredControllers are the cgroup v2 controllers that account limits use
// (ADR-0005).
var requiredControllers = []string{"cpu", "io", "memory", "pids"}

// CollectFacts reads facts from root, normally os.DirFS("/"). It only reads
// files, so it works unprivileged and can be tested with a fake tree.
func CollectFacts(root fs.FS) Facts {
	f := Facts{
		Hostname: readTrimmed(root, "proc/sys/kernel/hostname"),
		Kernel:   readTrimmed(root, "proc/sys/kernel/osrelease"),
		Arch:     runtime.GOARCH,
		CPUs:     runtime.NumCPU(),
	}
	if b, err := fs.ReadFile(root, "etc/os-release"); err == nil {
		f.OS = parseOSRelease(string(b))
	} else {
		f.Problems = append(f.Problems, "cannot read /etc/os-release")
	}
	if b, err := fs.ReadFile(root, "proc/meminfo"); err == nil {
		f.MemoryBytes = parseMemTotal(string(b))
	}
	if b, err := fs.ReadFile(root, "sys/fs/cgroup/cgroup.controllers"); err == nil {
		f.CgroupV2 = true
		f.CgroupControllers = strings.Fields(string(b))
	}

	if !supportedOS(f.OS) {
		name := f.OS.PrettyName
		if name == "" {
			name = "unknown"
		}
		f.Problems = append(f.Problems, fmt.Sprintf("unsupported operating system %q: Innkeeper supports Ubuntu 24.04 LTS and AlmaLinux 9", name))
	}
	if !f.CgroupV2 {
		f.Problems = append(f.Problems, "cgroup v2 (unified hierarchy) is not mounted at /sys/fs/cgroup")
	} else {
		for _, c := range requiredControllers {
			if !slices.Contains(f.CgroupControllers, c) {
				f.Problems = append(f.Problems, fmt.Sprintf("cgroup controller %q is not available", c))
			}
		}
	}
	f.SSHHostKeys, f.SSHPort = sshHostKeys(root), sshPort(root)
	if own, err := powerdns.OwnAddresses(); err == nil {
		for _, a := range own {
			f.Addresses = append(f.Addresses, a.String())
		}
		slices.Sort(f.Addresses)
	}
	f.Problems = append(f.Problems, webfs.CheckHost(root)...)
	f.Supported = len(f.Problems) == 0
	return f
}

func supportedOS(o OSRelease) bool {
	switch o.ID {
	case "ubuntu":
		return o.VersionID == "24.04"
	case "almalinux":
		return o.VersionID == "9" || strings.HasPrefix(o.VersionID, "9.")
	}
	return false
}

// parseOSRelease parses the os-release(5) format.
func parseOSRelease(s string) OSRelease {
	var o OSRelease
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		value = unquote(value)
		switch key {
		case "ID":
			o.ID = value
		case "ID_LIKE":
			o.IDLike = strings.Fields(value)
		case "VERSION_ID":
			o.VersionID = value
		case "PRETTY_NAME":
			o.PrettyName = value
		case "VERSION_CODENAME":
			o.VersionCodename = value
		}
	}
	return o
}

func unquote(v string) string {
	if len(v) >= 2 {
		switch {
		case v[0] == '"' && v[len(v)-1] == '"':
			if u, err := strconv.Unquote(v); err == nil {
				return u
			}
			return v[1 : len(v)-1]
		case v[0] == '\'' && v[len(v)-1] == '\'':
			return v[1 : len(v)-1]
		}
	}
	return v
}

// parseMemTotal returns MemTotal from /proc/meminfo in bytes, or 0.
func parseMemTotal(s string) uint64 {
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			n, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0
			}
			if len(fields) >= 3 && fields[2] == "kB" {
				n *= 1024
			}
			return n
		}
	}
	return 0
}

func readTrimmed(root fs.FS, name string) string {
	b, err := fs.ReadFile(root, name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Proto returns the facts as the control plane's API has them.
func (f Facts) Proto() *nodev1.NodeFacts {
	out := &nodev1.NodeFacts{
		Hostname:          f.Hostname,
		OsId:              f.OS.ID,
		OsVersion:         f.OS.VersionID,
		OsName:            f.OS.PrettyName,
		Kernel:            f.Kernel,
		Arch:              f.Arch,
		Cpus:              int32(min(f.CPUs, math.MaxInt32)), //nolint:gosec // capped above
		MemoryBytes:       f.MemoryBytes,
		CgroupV2:          f.CgroupV2,
		CgroupControllers: f.CgroupControllers,
		Supported:         f.Supported,
		Problems:          f.Problems,
		SshHostKeys:       f.SSHHostKeys,
		SshPort:           f.SSHPort,
		Addresses:         f.Addresses,
	}
	if u := f.Updates; u != nil {
		out.SystemUpdates = &nodev1.SystemUpdates{
			LookedAt: timestamppb.New(u.LookedAt), Waiting: u.Waiting, WaitingSecurity: u.Security, ByThemselves: u.ByThemselves, RestartWaits: u.RestartWaits,
		}
	}
	return out
}
