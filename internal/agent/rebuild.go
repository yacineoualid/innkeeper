// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/pki"
)

// `innkeeper-core restore` rebuilds a server (ADR-0028, decision 11). What the
// agent knows of the server and keeps on it is the agent's own business: the
// command asks innkeeperd for it, which has it from here.

// Look returns what is on the server.
func Look(root, stateDir string) (ownbackup.Present, error) {
	p := ownbackup.Present{Accounts: []ownbackup.PresentAccount{}}
	held := map[string]bool{}
	id, err := readNodeFile(stateDir)
	switch {
	case errors.Is(err, ErrNotJoined):
	case err != nil:
		return p, err
	default:
		p.NodeID = id.NodeID.String()
		if whole, err := LoadIdentity(stateDir); err == nil && time.Now().Before(whole.Cert.NotAfter) {
			p.Certificate = whole.Cert.Raw
		}
		d, err := loadDesired(stateDir, id.NodeID)
		if err != nil && !errors.Is(err, errOtherNode) {
			return p, err
		}
		for k, e := range d.objects {
			if k.Kind == account.Kind && e.obj.GetAccount().GetHeld() {
				held[e.obj.GetAccount().GetName()] = true
			}
		}
	}
	_, err = shadowUsers{root: root}.findUser(func(u User) bool {
		if u.UID >= account.MinUID && u.UID <= account.MaxUID {
			p.Accounts = append(p.Accounts, ownbackup.PresentAccount{Name: u.Name, UID: u.UID, Held: held[u.Name] || !isFolder(filepath.Join(root, u.Home))})
		}
		return false
	})
	slices.SortFunc(p.Accounts, func(a, b ownbackup.PresentAccount) int { return strings.Compare(a.Name, b.Name) })
	return p, err
}

func isFolder(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// TakeIdentity writes an identity that is read from r into the state directory,
// in the place of the one that is there. The agent must not run. The desired
// state of another node goes, as nothing of it is on the server.
func TakeIdentity(r io.Reader, stateDir string) error {
	var n ownbackup.Identity
	if err := json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&n); err != nil {
		return fmt.Errorf("read the identity: %w", err)
	}
	node, err := uuid.Parse(n.NodeID)
	if err != nil {
		return fmt.Errorf("the identity's node: %w", err)
	}
	if _, _, err := net.SplitHostPort(n.Address); err != nil {
		return fmt.Errorf("the control plane's address: %w", err)
	}
	ca, err := x509.ParseCertificate(n.CA)
	if err != nil {
		return fmt.Errorf("the certificate authority: %w", err)
	}
	key, err := pki.ParseKey(n.Key)
	if err != nil {
		return fmt.Errorf("the identity's key: %w", err)
	}
	cert, err := checkCertificate(n.Certificate, ca, key, node)
	if err != nil {
		return err
	}
	if old, err := readNodeFile(stateDir); err != nil || old.NodeID != node {
		if err := os.Remove(filepath.Join(stateDir, desiredFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return (&Identity{NodeID: node, Address: n.Address, CA: ca, Key: key, Cert: cert}).Save(stateDir)
}
