// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/pki"
)

func newIdentity(t *testing.T, node uuid.UUID) ownbackup.Identity {
	t.Helper()
	ca, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := pki.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	csr, err := pki.CertificateRequest(key, "x")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.SignNode(csr, node, time.Now(), pki.NodeLifetime)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return ownbackup.Identity{NodeID: node.String(), Address: "127.0.0.1:8444", CA: ca.Cert.Raw, Certificate: cert.Raw, Key: der}
}

func take(t *testing.T, n ownbackup.Identity, dir string) error {
	t.Helper()
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	return TakeIdentity(bytes.NewReader(b), dir)
}

func TestRebuiltServer(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "var/lib/innkeeper/agent")
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	passwd := func(lines string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("root:x:0:0::/root:/bin/sh\nada:x:1000:1000::/home/ada:/bin/sh\n"+lines), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	look := func() ownbackup.Present {
		t.Helper()
		p, err := Look(root, dir)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	passwd("")
	if p := look(); p.NodeID != "" || len(p.Accounts) != 0 {
		t.Errorf("a new server has %+v", p)
	}

	first := uuid.New()
	n := newIdentity(t, first)
	if err := take(t, n, dir); err != nil {
		t.Fatal(err)
	}
	id, err := LoadIdentity(dir)
	if err != nil || id.NodeID != first || id.Address != n.Address || !bytes.Equal(id.Cert.Raw, n.Certificate) {
		t.Fatalf("the identity is %+v, %v", id, err)
	}
	d, err := loadDesired(dir, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.apply(&agentv1.DesiredState{Replace: true, Synced: true, Revision: 7, Objects: []*agentv1.DesiredObject{
		{Kind: account.Kind, Id: uuid.NewString(), Generation: 1, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "alice", Uid: 100001}}},
		{Kind: account.Kind, Id: uuid.NewString(), Generation: 1, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "bob", Uid: 100000, Held: true}}},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{"home/alice", "home/bob"} {
		if err := os.MkdirAll(filepath.Join(root, home), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// Carol's home is gone, such as with its disk.
	passwd("bob:x:100000:100000::/home/bob:/x\nalice:x:100001:100001::/home/alice:/x\ncarol:x:100002:100002::/home/carol:/x\n")
	if p := look(); p.NodeID != first.String() || !bytes.Equal(p.Certificate, n.Certificate) ||
		!slices.Equal(p.Accounts, []ownbackup.PresentAccount{{Name: "alice", UID: 100001}, {Name: "bob", UID: 100000, Held: true}, {Name: "carol", UID: 100002, Held: true}}) {
		t.Errorf("it has %+v", p)
	}

	// Without its key, the certificate is of no use.
	pair, err := os.ReadFile(filepath.Join(dir, keyPairFile)) //nolint:gosec // a test's
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, keyPairFile), pair[:len(pair)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if p := look(); p.NodeID != first.String() || p.Certificate != nil {
		t.Errorf("without the key it has %+v", p)
	}

	// The same node with a new certificate keeps what it is to do; another one
	// does not.
	if err := take(t, newIdentity(t, first), dir); err != nil {
		t.Fatal(err)
	}
	if d, err := loadDesired(dir, first); err != nil || d.Revision() != 7 {
		t.Errorf("the desired state is at %d, %v", d.Revision(), err)
	}
	second := uuid.New()
	if err := take(t, newIdentity(t, second), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, desiredFile)); err == nil {
		t.Error("another node's desired state stayed")
	}

	for name, change := range map[string]func(*ownbackup.Identity){
		"another node's certificate": func(n *ownbackup.Identity) { n.NodeID = first.String() },
		"another key":                func(n *ownbackup.Identity) { n.Key = newIdentity(t, second).Key },
		"another authority":          func(n *ownbackup.Identity) { n.CA = newIdentity(t, second).CA },
		"no address":                 func(n *ownbackup.Identity) { n.Address = "" },
	} {
		bad := newIdentity(t, second)
		change(&bad)
		if err := take(t, bad, dir); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if id, err := LoadIdentity(dir); err != nil || id.NodeID != second {
		t.Errorf("a refused identity did harm: %+v, %v", id, err)
	}
}
