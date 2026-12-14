// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const ubuntuRelease = `PRETTY_NAME="Ubuntu 24.04.3 LTS"
NAME="Ubuntu"
VERSION_ID="24.04"
VERSION="24.04.3 LTS (Noble Numbat)"
ID=ubuntu
ID_LIKE=debian
`

const almaRelease = `NAME="AlmaLinux"
VERSION="9.7 (Moss Jungle Cat)"
ID="almalinux"
ID_LIKE="rhel centos fedora"
VERSION_ID="9.7"
PRETTY_NAME="AlmaLinux 9.7 (Moss Jungle Cat)"
`

func node(osRelease, controllers string) fstest.MapFS {
	m := fstest.MapFS{
		"etc/os-release":                  {Data: []byte(osRelease)},
		"proc/sys/kernel/hostname":        {Data: []byte("web1\n")},
		"proc/sys/kernel/osrelease":       {Data: []byte("6.8.0-90-generic\n")},
		"proc/meminfo":                    {Data: []byte("MemTotal:       16303512 kB\nMemFree:         1000 kB\n")},
		"proc/sys/fs/protected_hardlinks": {Data: []byte("1\n")},
	}
	if controllers != "" {
		m["sys/fs/cgroup/cgroup.controllers"] = &fstest.MapFile{Data: []byte(controllers)}
	}
	return m
}

func TestCollectFactsSupported(t *testing.T) {
	for name, release := range map[string]string{"ubuntu": ubuntuRelease, "almalinux": almaRelease} {
		t.Run(name, func(t *testing.T) {
			f := CollectFacts(node(release, "cpuset cpu io memory hugetlb pids rdma misc\n"))
			if !f.Supported || len(f.Problems) != 0 {
				t.Fatalf("Supported = %v, problems = %v", f.Supported, f.Problems)
			}
			if f.OS.ID != name {
				t.Errorf("OS.ID = %q, want %q", f.OS.ID, name)
			}
			if f.Hostname != "web1" || f.Kernel != "6.8.0-90-generic" {
				t.Errorf("Hostname, Kernel = %q, %q", f.Hostname, f.Kernel)
			}
			if f.MemoryBytes != 16303512*1024 {
				t.Errorf("MemoryBytes = %d", f.MemoryBytes)
			}
			if !f.CgroupV2 || !slices.Contains(f.CgroupControllers, "io") {
				t.Errorf("cgroup = %v %v", f.CgroupV2, f.CgroupControllers)
			}
		})
	}
}

func TestCollectFactsAlmaLinuxIDLike(t *testing.T) {
	f := CollectFacts(node(almaRelease, "cpu io memory pids"))
	if want := []string{"rhel", "centos", "fedora"}; !slices.Equal(f.OS.IDLike, want) {
		t.Errorf("IDLike = %v, want %v", f.OS.IDLike, want)
	}
	if f.OS.PrettyName != "AlmaLinux 9.7 (Moss Jungle Cat)" {
		t.Errorf("PrettyName = %q", f.OS.PrettyName)
	}
}

func TestCollectFactsProblems(t *testing.T) {
	tests := []struct {
		name, release, controllers, wantProblem string
	}{
		{"old ubuntu", strings.ReplaceAll(ubuntuRelease, "24.04", "22.04"), "cpu io memory pids", "unsupported operating system"},
		{"debian", "ID=debian\nVERSION_ID=\"13\"\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n", "cpu io memory pids", "Debian GNU/Linux 13"},
		{"cgroup v1", ubuntuRelease, "", "cgroup v2"},
		{"missing io controller", ubuntuRelease, "cpu memory pids", `controller "io"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := CollectFacts(node(tt.release, tt.controllers))
			if f.Supported {
				t.Fatal("Supported = true, want false")
			}
			if !slices.ContainsFunc(f.Problems, func(p string) bool { return strings.Contains(p, tt.wantProblem) }) {
				t.Errorf("problems %q do not mention %q", f.Problems, tt.wantProblem)
			}
		})
	}
}

func TestCollectFactsEmptyRoot(t *testing.T) {
	f := CollectFacts(fstest.MapFS{})
	if f.Supported || len(f.Problems) < 2 {
		t.Fatalf("Supported = %v, problems = %v", f.Supported, f.Problems)
	}
}

func TestCollectFactsHardlinks(t *testing.T) {
	m := node(ubuntuRelease, "cpu io memory pids")
	m["proc/sys/fs/protected_hardlinks"] = &fstest.MapFile{Data: []byte("0\n")}
	f := CollectFacts(m)
	if f.Supported || !slices.ContainsFunc(f.Problems, func(p string) bool { return strings.Contains(p, "protected_hardlinks") }) {
		t.Fatalf("Supported = %v, problems = %v", f.Supported, f.Problems)
	}
}
