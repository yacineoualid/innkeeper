// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestSystemUpdates(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	ubuntu := fstest.MapFS{"etc/os-release": {Data: []byte("ID=ubuntu\n")}, "proc/sys/kernel/osrelease": {Data: []byte("6.8.0-90-generic\n")}}
	alma := fstest.MapFS{"etc/os-release": {Data: []byte("ID=\"almalinux\"\n")}}
	with := func(root fstest.MapFS, name, content string) fstest.MapFS {
		out := fstest.MapFS{name: {Data: []byte(content)}}
		for k, v := range root {
			out[k] = v
		}
		return out
	}
	const insts = "Inst tar [1.35-3] (1.35-4 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])\nInst vim [9] (10 Ubuntu:24.04/noble-updates [amd64])\nInst linux-image-6.8.0-91-generic (6.8 Ubuntu:24.04/noble-security [amd64])\nConf tar (1.35-4 …)\n"
	const checks = "\nshadow-utils.x86_64      2:4.9-17.el9_9.1        baseos\nsystemd.x86_64           252-79.el9     baseos\nObsoleting Packages\nold.x86_64  1  baseos\n"
	const advisories = "ALSA-2026:1 Important/Sec. shadow-utils-2:4.9-17.el9_9.1.x86_64\nALSA-2026:2 Moderate/Sec.  shadow-utils-2:4.9-17.el9_9.1.x86_64\n"
	type said struct {
		out  string
		code int
	}
	for name, c := range map[string]struct {
		root   fs.FS
		kernel string
		says   map[string]said
		want   *SystemUpdates
	}{
		"ubuntu, by itself, with a new kernel": {
			with(ubuntu, "usr/bin/unattended-upgrade", ""), "vmlinuz-6.8.0-91-generic",
			map[string]said{"apt-get": {insts, 0}, "apt-config": {"APT::Periodic \"\";\nAPT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n", 0}},
			&SystemUpdates{now, 2, 1, true, true},
		},
		"ubuntu, turned off": {
			with(ubuntu, "usr/bin/unattended-upgrade", ""), "vmlinuz-6.8.0-90-generic",
			map[string]said{"apt-get": {"", 0}, "apt-config": {"APT::Periodic::Enable \"0\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n", 0}},
			&SystemUpdates{now, 0, 0, false, false},
		},
		"ubuntu, without the program": {
			with(ubuntu, "run/reboot-required", ""), "",
			map[string]said{"apt-get": {"", 0}, "apt-config": {"APT::Periodic::Unattended-Upgrade \"1\";\n", 0}},
			&SystemUpdates{now, 0, 0, false, true},
		},
		"ubuntu, that does not say": {ubuntu, "", map[string]said{"apt-get": {"", 100}}, nil},
		"alma": {
			alma, "",
			map[string]said{"dnf check-update": {checks, 100}, "dnf updateinfo": {advisories, 0}, "dnf needs-restarting": {"", 1}, "systemctl": {"disabled\n", 1}},
			&SystemUpdates{now, 2, 1, false, true},
		},
		"alma, by itself": {
			with(alma, "etc/dnf/automatic.conf", "[commands]\n# apply_updates = no\napply_updates = yes\n"), "",
			map[string]said{"dnf check-update": {"", 0}, "dnf updateinfo": {"", 0}, "dnf needs-restarting": {"", 0}, "systemctl dnf-automatic.timer": {"enabled\n", 0}, "systemctl": {"disabled\n", 1}},
			&SystemUpdates{now, 0, 0, true, false},
		},
		"alma, which only downloads": {
			with(alma, "etc/dnf/automatic.conf", "apply_updates = no\n"), "",
			map[string]said{"dnf check-update": {"", 0}, "dnf updateinfo": {"", 0}, "dnf needs-restarting": {"", 0}, "systemctl dnf-automatic.timer": {"enabled\n", 0}, "systemctl": {"disabled\n", 1}},
			&SystemUpdates{now, 0, 0, false, false},
		},
		"alma, without a network": {alma, "", map[string]said{"dnf check-update": {"", 1}}, nil},
	} {
		s := &systemLooks{
			root: c.root, now: func() time.Time { return now },
			readLink: func(string) (string, error) {
				if c.kernel == "" {
					return "", fs.ErrNotExist
				}
				return c.kernel, nil
			},
			output: func(_ context.Context, name string, args ...string) (string, int, error) {
				for _, a := range args {
					if r, ok := c.says[name+" "+a]; ok {
						return r.out, r.code, nil
					}
				}
				r, ok := c.says[name]
				if !ok {
					t.Errorf("%s: it runs %s %s", name, name, strings.Join(args, " "))
				}
				return r.out, r.code, nil
			},
		}
		got := s.look(t.Context())
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
