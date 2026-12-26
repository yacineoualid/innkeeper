// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// How a zone is signed, in the database.
const (
	signingOn      = "on"
	signingLeaving = "leaving"
)

// signersRemembered is for how long resolvers may go on believing that a domain
// is signed after the registry has forgotten its key: as long as a DS record is
// remembered, which is a day with most, and as much again.
const signersRemembered = 48 * time.Hour

var errStillSigned = connect.NewError(connect.CodeFailedPrecondition,
	"the registry says that this domain is signed (DNSSEC). Without its zone here, nobody would find it for days, wherever it leads then. Turn DNSSEC off first, on the domain's page, and have the DS record removed at the registrar")

func zoneKeyAAD(id uuid.UUID) []byte { return []byte("zone-key/" + id.String()) }

// zoneKey is a zone's key as the servers get it; nil for none.
func zoneKey(ctx context.Context, q *db.Queries, z db.Zone) (*agentv1.ZoneKey, error) {
	if z.Signing == "" {
		return nil, nil
	}
	k, err := q.GetZoneKey(ctx, z.ID)
	if err != nil {
		return nil, err
	}
	return &agentv1.ZoneKey{Dnskey: k.Dnskey, Private: &agentv1.SealedValue{Sealed: k.Private, Aad: zoneKeyAAD(z.ID)}, Leaving: z.Signing == signingLeaving}, nil
}

// dnssecOf says how far it is with a zone's signatures.
func dnssecOf(z db.Zone, public string) *hostingv1.Dnssec {
	m := &hostingv1.Dnssec{Registry: z.FoundSigners, State: hostingv1.DnssecState_DNSSEC_STATE_OFF}
	if z.Signing != "" {
		if ds, err := zone.SignerOf(z.Name, public); err == nil {
			m.KeyTag, m.Algorithm, m.DigestType, m.Digest, m.Ds, m.Dnskey = uint32(ds.Tag), uint32(ds.Algorithm), uint32(ds.DigestType), ds.Digest, ds.String(), public
		}
	}
	known := z.Signing != "" && zone.Known(z.Name, public, z.FoundSigners)
	switch {
	case len(z.FoundSigners) > 0 && !known:
		m.State = hostingv1.DnssecState_DNSSEC_STATE_WRONG
	case z.Signing == signingLeaving:
		m.State = hostingv1.DnssecState_DNSSEC_STATE_LEAVING
		if len(z.FoundSigners) == 0 && z.SignersSeenAt != nil {
			m.SafeAt = timestamppb.New(z.SignersSeenAt.Add(signersRemembered))
		}
	case known:
		m.State = hostingv1.DnssecState_DNSSEC_STATE_PROTECTED
	case z.Signing == signingOn:
		m.State = hostingv1.DnssecState_DNSSEC_STATE_WAITING
	}
	return m
}

// unsignedSerial is the number of a zone's version when its signatures go. While
// it is signed, the name servers add the weeks since 1970 to it, so that it grows
// with the new signatures of each week. It must not be less than before, or name
// servers elsewhere would keep the old version.
func unsignedSerial(z db.Zone, now time.Time) int64 { return max(serialAt(now), z.Serial+4096) }

// forgotten reports whether nobody believes any more that a zone is signed.
func forgotten(z db.Zone, now time.Time) bool {
	return len(z.FoundSigners) == 0 && (z.SignersSeenAt == nil || now.Sub(*z.SignersSeenAt) >= signersRemembered)
}

// sign runs a change of a zone's signing in a transaction that has the zone
// locked, writes it down, and has the name servers get it.
func (h zoneHandler) sign(ctx context.Context, zoneID, what string, do func(q *db.Queries, z db.Zone, by uuid.UUID, now time.Time) (signing, action string, err error)) (*hostingv1.Zone, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(zoneID)
	if err != nil {
		return nil, errNoZone
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		z, a, err := lockZone(ctx, q, id)
		if err != nil {
			return err
		}
		signing, action, err := do(q, z, p.UserID, now)
		if err != nil || action == "" {
			return err
		}
		serial := serialAt(now)
		if signing == "" {
			serial = unsignedSerial(z, now)
		}
		if _, err := q.SetZoneSigning(ctx, db.SetZoneSigningParams{ID: id, Signing: signing, Serial: serial, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "zone", TargetID: id.String(), Details: map[string]string{"name": z.Name, "project": a.Name},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, what, err)
	}
	return h.one(ctx, id)
}

func (h zoneHandler) SignZone(ctx context.Context, req *hostingv1.SignZoneRequest) (*hostingv1.SignZoneResponse, error) {
	m, err := h.sign(ctx, req.GetZoneId(), "sign a zone", func(q *db.Queries, z db.Zone, by uuid.UUID, now time.Time) (string, string, error) {
		switch z.Signing {
		case signingOn:
			return "", "", nil
		case signingLeaving:
			return signingOn, audit.ActionZoneSigned, nil // with the same key
		}
		k, err := zone.NewKey(z.Name)
		if err != nil {
			return "", "", err
		}
		sealed, err := containerHandler(h).seal(k.Private, zoneKeyAAD(z.ID))
		if err != nil {
			return "", "", err
		}
		return signingOn, audit.ActionZoneSigned, q.InsertZoneKey(ctx, db.InsertZoneKeyParams{ZoneID: z.ID, Dnskey: k.Public, Private: sealed, CreatedBy: &by, Now: now})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SignZoneResponse{Zone: m}, nil
}

func (h zoneHandler) UnsignZone(ctx context.Context, req *hostingv1.UnsignZoneRequest) (*hostingv1.UnsignZoneResponse, error) {
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	// As the registry has it now, and not up to an hour ago.
	z, err := h.s.store.Queries().GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return nil, errNoZone
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone", err)
	}
	if err := h.s.lookAtZone(ctx, id, z.Name, z.Leads); err != nil {
		return nil, h.s.registryFail(ctx, z.Name, err)
	}
	m, err := h.sign(ctx, req.GetZoneId(), "take a zone's signatures away", func(q *db.Queries, z db.Zone, _ uuid.UUID, now time.Time) (string, string, error) {
		switch {
		case z.Signing == "":
			return "", "", nil
		case forgotten(z, now):
			return "", audit.ActionZoneUnsigned, q.DeleteZoneKey(ctx, z.ID)
		case z.Signing == signingLeaving:
			return "", "", nil
		}
		return signingLeaving, audit.ActionZoneLeaving, nil
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.UnsignZoneResponse{Zone: m}, nil
}

// endSigning takes the signatures from a zone that waits for that, once nobody
// believes any more that it is signed.
func (s *Service) endSigning(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	z, err := q.LockZone(ctx, id)
	now := s.cfg.Now()
	if err != nil || z.RemovedAt != nil || z.Signing != signingLeaving || !forgotten(z, now) {
		return err
	}
	if err := q.DeleteZoneKey(ctx, id); err != nil {
		return err
	}
	if _, err := q.SetZoneSigning(ctx, db.SetZoneSigningParams{ID: id, Signing: "", Serial: unsignedSerial(z, now), Now: now}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionZoneUnsigned, TargetType: "zone", TargetID: id.String(), Details: map[string]string{"name": z.Name}}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
}
