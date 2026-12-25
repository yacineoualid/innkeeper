// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Move is what may be different after an installation was put back from its
// backup (ADR-0028, decision 11).
type Move struct {
	// Addresses are the server's own. If the public one of the settings is not
	// among them, and they have another, that takes its place. None if the
	// server is the same.
	Addresses []netip.Addr
	// Backups are the settings of where they go; nil if they stay. S3Secret is
	// the bucket's secret key; empty if it stays.
	Backups  *setupv1.Backups
	S3Secret string
}

// Move changes the settings in the transaction that readies a database that was
// put back, and returns the public addresses that it changed, as old and new.
func (s *Service) Move(ctx context.Context, tx pgx.Tx, q *db.Queries, m Move) (addresses [][2]string, err error) {
	row, err := q.LockInstallationSetup(ctx)
	if err != nil {
		return nil, err
	}
	old, err := readAnswers(row.Answers)
	if err != nil {
		return nil, fmt.Errorf("read the setup answers: %w", err)
	}
	a := proto.CloneOf(old)
	if id := a.GetIdentity(); id != nil {
		for _, at := range []struct {
			is  *string
			fit func(netip.Addr) bool
		}{{&id.PublicIpv4, netip.Addr.Is4}, {&id.PublicIpv6, netip.Addr.Is6}} {
			if now := publicNow(*at.is, m.Addresses, at.fit); now != *at.is {
				addresses = append(addresses, [2]string{*at.is, now})
				*at.is = now
			}
		}
	}
	if m.Backups != nil {
		a.Backups = proto.CloneOf(m.Backups)
	}
	if m.S3Secret != "" {
		if s.keyring == nil {
			return nil, errors.New("no key-encryption key to seal secrets with")
		}
		sealed, err := s.keyring.Seal([]byte(m.S3Secret), secretAAD(SecretS3))
		if err != nil {
			return nil, err
		}
		if err := q.PutSettingsSecret(ctx, db.PutSettingsSecretParams{Name: SecretS3, Sealed: sealed, Now: s.cfg.Now()}); err != nil {
			return nil, err
		}
	}
	changed := changedAreas(old, a)
	if len(changed) == 0 {
		return nil, nil
	}
	b, err := answersJSON.Marshal(a)
	if err != nil {
		return nil, err
	}
	if err := q.SaveSetupAnswers(ctx, db.SaveSetupAnswersParams{Answers: b, Profile: row.Profile, Now: s.cfg.Now()}); err != nil {
		return nil, err
	}
	return addresses, s.publish(ctx, tx, changed)
}

// publicNow is a public address of the settings, or the server's own if it is
// no longer that. An address that the settings do not have stays away, and one
// of a server behind a router cannot be told from the server's own.
func publicNow(was string, own []netip.Addr, fit func(netip.Addr) bool) string {
	if was == "" || slices.ContainsFunc(own, func(ip netip.Addr) bool { return ip.String() == was }) {
		return was
	}
	for _, ip := range own {
		if fit(ip) && isPublic(ip) {
			return ip.String()
		}
	}
	return was
}
