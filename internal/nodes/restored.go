// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A database that was put back from a backup is older than what the servers
// know (ADR-0028, decision 11). They start over with their desired state, but
// what the database does not name stays on them. And a server that renewed its
// certificate since the backup is still the same server.

// Restored has every server start over, in the transaction that readies a
// database that was put back. What a server was still to remove stays on it:
// it may have come back since the backup, and nothing is to go because of an
// old database.
func (s *Service) Restored(ctx context.Context, q *db.Queries, now time.Time) error {
	rows, err := q.AllTombstones(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := q.DeleteNodeObject(ctx, db.DeleteNodeObjectParams(r)); err != nil {
			return err
		}
		if fn := s.deleted[r.Kind]; fn != nil {
			if err := fn(ctx, q, r.ObjectID, now); err != nil {
				return fmt.Errorf("%s %s: %w", r.Kind, r.ObjectID, err)
			}
		}
	}
	if err := q.NodesRestored(ctx, db.NodesRestoredParams{Now: now, Revision: now.UnixMilli()}); err != nil {
		return fmt.Errorf("have the servers start over: %w", err)
	}
	return nil
}

// SkipUserIDs keeps new projects from getting the numbers of projects that
// servers may have and the database does not know.
func SkipUserIDs(ctx context.Context, q *db.Queries) error {
	if err := q.SkipAccountUIDs(ctx, maxSkipped); err != nil {
		return fmt.Errorf("skip user IDs: %w", err)
	}
	return nil
}

// Replaced says that a node is another server from now on, which has said
// nothing yet.
func Replaced(ctx context.Context, q *db.Queries, node uuid.UUID) error {
	if err := q.ForgetNodeReports(ctx, node); err != nil {
		return fmt.Errorf("forget what the old server said: %w", err)
	}
	return nil
}

// NewCertificate makes a key and a certificate for a node that is part of the
// installation. It takes the place of all that the node had.
func (s *Service) NewCertificate(ctx context.Context, q *db.Queries, node uuid.UUID) (*ecdsa.PrivateKey, *x509.Certificate, error) {
	key, err := pki.NewKey()
	if err != nil {
		return nil, nil, err
	}
	csr, err := pki.CertificateRequest(key, node.String())
	if err != nil {
		return nil, nil, err
	}
	cert, err := s.ca.SignNode(csr, node, s.cfg.Now(), s.cfg.NodeLifetime)
	if err != nil {
		return nil, nil, err
	}
	n, err := q.SetNodeCertificate(ctx, db.SetNodeCertificateParams{ID: node, CertSerial: pki.Serial(cert), CertExpiresAt: cert.NotAfter})
	if err == nil && n == 0 {
		err = fmt.Errorf("the server %s is not part of the installation", node)
	}
	return key, cert, err
}

// KeepCertificate has a node go on with the certificate that its agent has,
// whichever the database knew. It fails if that is not the node's own.
func (s *Service) KeepCertificate(ctx context.Context, q *db.Queries, node uuid.UUID, der []byte) error {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: s.ca.Pool(), CurrentTime: s.cfg.Now(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return err
	}
	if id, ok := pki.NodeID(cert); !ok || id != node {
		return errors.New("the certificate is another server's")
	}
	n, err := q.SetNodeCertificate(ctx, db.SetNodeCertificateParams{ID: node, CertSerial: pki.Serial(cert), CertExpiresAt: cert.NotAfter})
	if err == nil && n == 0 {
		err = fmt.Errorf("the server %s is not part of the installation", node)
	}
	return err
}

// adopt accepts a node's certificate that the database does not know, if it was
// signed between the backup that the database was put back from and that. It
// comes from our own CA, and is newer than the one that we know, so the node
// itself renewed it.
func (s *Service) adopt(ctx context.Context, n db.Node, cert *x509.Certificate) (bool, error) {
	if n.RestoredAt == nil || !cert.NotAfter.After(n.CertExpiresAt) || cert.NotBefore.After(*n.RestoredAt) {
		return false, nil
	}
	adopted, err := s.store.Queries().AdoptNodeCertificate(ctx, db.AdoptNodeCertificateParams{ID: n.ID, CertSerial: pki.Serial(cert), CertExpiresAt: cert.NotAfter})
	if err != nil || adopted == 0 {
		return false, err
	}
	s.log.InfoContext(ctx, "a server renewed its certificate after the backup that the database was put back from", "node", n.ID, "name", n.Name)
	return true, nil
}
