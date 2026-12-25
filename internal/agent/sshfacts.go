// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshHostKeys returns the server's SSH host keys' fingerprints, as
// ssh-keygen -l shows them, such as "ED25519 SHA256:…", for people to check
// on their first connection (ADR-0024).
func sshHostKeys(root fs.FS) []string {
	files, _ := fs.Glob(root, "etc/ssh/ssh_host_*_key.pub")
	var out []string
	for _, f := range files {
		b, err := fs.ReadFile(root, f)
		if err != nil {
			continue
		}
		k, _, _, _, err := ssh.ParseAuthorizedKey(b)
		if err != nil {
			continue
		}
		out = append(out, hostKeyLabel(k.Type())+" "+ssh.FingerprintSHA256(k))
	}
	slices.Sort(out)
	return out
}

// hostKeyLabel names a key type as ssh-keygen -l does.
func hostKeyLabel(t string) string {
	switch {
	case t == ssh.KeyAlgoED25519:
		return "ED25519"
	case strings.HasPrefix(t, "ecdsa-"):
		return "ECDSA"
	case t == ssh.KeyAlgoRSA:
		return "RSA"
	}
	return strings.ToUpper(t)
}

// sshPort returns the port sshd listens on, from its settings: the first
// Port outside a Match block, following Include as sshd does. It is 22 when
// none is set, and 0 without sshd's settings. On Ubuntu, a generator makes
// the systemd socket's port from the same setting.
func sshPort(root fs.FS) uint32 {
	if _, err := fs.Stat(root, "etc/ssh/sshd_config"); err != nil {
		return 0
	}
	if p, ok := findSSHPort(root, "etc/ssh/sshd_config", 0); ok {
		return p
	}
	return 22
}

func findSSHPort(root fs.FS, name string, depth int) (uint32, bool) {
	if depth > 8 {
		return 0, false
	}
	b, err := fs.ReadFile(root, name)
	if err != nil {
		return 0, false
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		// sshd also takes "Keyword=value".
		if k, v, ok := strings.Cut(f[0], "="); ok {
			f = append([]string{k, v}, f[1:]...)
		}
		switch strings.ToLower(f[0]) {
		case "match":
			// What follows is conditional, to the end of this file.
			return 0, false
		case "port":
			if len(f) > 1 {
				if p, err := strconv.ParseUint(f[1], 10, 16); err == nil && p > 0 {
					return uint32(p), true
				}
			}
		case "include":
			for _, pattern := range f[1:] {
				if !path.IsAbs(pattern) {
					pattern = "/etc/ssh/" + pattern
				}
				matches, _ := fs.Glob(root, strings.TrimPrefix(path.Clean(pattern), "/"))
				slices.Sort(matches)
				for _, m := range matches {
					if p, ok := findSSHPort(root, m, depth+1); ok {
						return p, true
					}
				}
			}
		}
	}
	return 0, false
}
