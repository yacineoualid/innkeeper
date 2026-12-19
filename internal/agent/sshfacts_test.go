// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"slices"
	"testing"
	"testing/fstest"

	"golang.org/x/crypto/ssh"
)

func TestSSHHostKeys(t *testing.T) {
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	ed, _ := ssh.NewPublicKey(edPub)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecKey, _ := ssh.NewPublicKey(&ec.PublicKey)
	root := fstest.MapFS{
		"etc/ssh/ssh_host_ed25519_key.pub": {Data: ssh.MarshalAuthorizedKey(ed)},
		"etc/ssh/ssh_host_ecdsa_key.pub":   {Data: ssh.MarshalAuthorizedKey(ecKey)},
		"etc/ssh/ssh_host_ed25519_key":     {Data: []byte("private, never read")},
		"etc/ssh/ssh_host_rsa_key.pub":     {Data: []byte("not a key")},
	}
	want := []string{"ECDSA " + ssh.FingerprintSHA256(ecKey), "ED25519 " + ssh.FingerprintSHA256(ed)}
	slices.Sort(want)
	if got := sshHostKeys(root); !slices.Equal(got, want) {
		t.Errorf("sshHostKeys = %q, want %q", got, want)
	}
	if got := sshHostKeys(fstest.MapFS{}); len(got) != 0 {
		t.Errorf("without keys: %q", got)
	}
}

func TestSSHPort(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  uint32
	}{
		{"no sshd", nil, 0},
		{"the default", map[string]string{"etc/ssh/sshd_config": "Include /etc/ssh/sshd_config.d/*.conf\nPasswordAuthentication no\n"}, 22},
		{"in the main file", map[string]string{"etc/ssh/sshd_config": "# Port 99\nPort 2222\nPort 3333\n"}, 2222},
		{"with an equals sign", map[string]string{"etc/ssh/sshd_config": "Port=2200\n"}, 2200},
		{"in a drop-in, before the main file's", map[string]string{
			"etc/ssh/sshd_config":                 "Include /etc/ssh/sshd_config.d/*.conf\nPort 22\n",
			"etc/ssh/sshd_config.d/50-admin.conf": "Port 4444\n",
		}, 4444},
		{"a relative Include", map[string]string{
			"etc/ssh/sshd_config":        "Include extra/*.conf\n",
			"etc/ssh/extra/10-port.conf": "port 5555\n",
		}, 5555},
		// Innkeeper's own drop-in comes first and holds only a Match block,
		// which must not hide the Port after it in the main file.
		{"after a drop-in's Match block", map[string]string{
			"etc/ssh/sshd_config":                     "Include /etc/ssh/sshd_config.d/*.conf\nPort 6666\n",
			"etc/ssh/sshd_config.d/00-innkeeper.conf": "Match Group innkeeper-accounts\n    Port 1\n",
		}, 6666},
		{"only in a Match block", map[string]string{"etc/ssh/sshd_config": "Match User admin\n    Port 7777\n"}, 22},
		{"not a port", map[string]string{"etc/ssh/sshd_config": "Port ssh\nPort 70000\n"}, 22},
	} {
		root := fstest.MapFS{}
		for name, data := range tc.files {
			root[name] = &fstest.MapFile{Data: []byte(data)}
		}
		if got := sshPort(root); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}
