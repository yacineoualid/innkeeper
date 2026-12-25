// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/sshkey"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// sshKeyHandler implements innkeeper.hosting.v1.SshKeyService (ADR-0024).
// A project's keys travel in its account's object in the desired state, so
// a change to them is a change to the account.
type sshKeyHandler struct{ s *Service }

var errNoSSHKey = connect.NewError(connect.CodeNotFound, "no SSH key has this ID")

func (h sshKeyHandler) ListSshKeys(ctx context.Context, req *hostingv1.ListSshKeysRequest) (*hostingv1.ListSshKeysResponse, error) {
	q := h.s.store.Queries()
	var params db.ListSshKeysParams
	out := &hostingv1.ListSshKeysResponse{}
	switch {
	case req.GetProjectId() != "" && req.GetAddedBy() == "":
		id, err := uuid.Parse(req.GetProjectId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
		}
		a, err := q.GetHostingAccount(ctx, id)
		if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
			return nil, errNoProject
		}
		if err != nil {
			return nil, h.s.fail(ctx, "read the project", err)
		}
		ipv4, _, err := setup.PublicAddresses(ctx, q)
		if err != nil {
			return nil, h.s.fail(ctx, "read the server's address", err)
		}
		out.Connection = &hostingv1.SshConnection{User: a.Name, Host: ipv4, Port: 22}
		// What the project's server reported about its sshd.
		n, err := q.GetNode(ctx, a.NodeID)
		if err != nil {
			return nil, h.s.fail(ctx, "read the project's server", err)
		}
		var facts nodev1.NodeFacts
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(n.Facts, &facts); err == nil {
			if p := facts.GetSshPort(); p > 0 && p <= 65535 {
				out.Connection.Port = p
			}
			out.Connection.HostKeys = facts.GetSshHostKeys()
		}
		params.AccountID = &id
	case req.GetAddedBy() != "" && req.GetProjectId() == "":
		id, err := uuid.Parse(req.GetAddedBy())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the user ID is not valid")
		}
		params.CreatedBy = &id
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "give a project or a person, not both")
	}
	rows, err := q.ListSshKeys(ctx, params)
	if err != nil {
		return nil, h.s.fail(ctx, "list SSH keys", err)
	}
	for _, r := range rows {
		out.Keys = append(out.Keys, sshKeyMessage(r))
	}
	return out, nil
}

func sshKeyMessage(r db.ListSshKeysRow) *hostingv1.SshKey {
	return &hostingv1.SshKey{
		Id: r.ID.String(), ProjectId: r.AccountID.String(), ProjectName: r.AccountName,
		Name: r.Name, Type: r.Type, Fingerprint: r.Fingerprint,
		CreatedAt: timestamppb.New(r.CreatedAt), CreatedBy: r.CreatedByName,
	}
}

func (h sshKeyHandler) AddSshKey(ctx context.Context, req *hostingv1.AddSshKeyRequest) (*hostingv1.AddSshKeyResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	name := sshkey.CleanName(req.GetName())
	if err := sshkey.CheckName(name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	key, err := sshkey.Parse(req.GetPublicKey())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var added db.SshKey
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		if err := plans.Allow(ctx, q, a.ID, plans.SSH); err != nil {
			return err
		}
		n, err := q.CountSshKeys(ctx, accountID)
		if err != nil {
			return err
		}
		if n >= sshkey.MaxPerProject {
			return connect.NewError(connect.CodeResourceExhausted,
				"a project can have at most "+strconv.Itoa(sshkey.MaxPerProject)+" SSH keys; remove one first")
		}
		added, err = q.InsertSshKey(ctx, db.InsertSshKeyParams{
			AccountID: accountID, Name: name, Type: key.Type, PublicKey: key.Blob,
			Fingerprint: key.Fingerprint, CreatedBy: &p.UserID, Now: now,
		})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeAlreadyExists, "the project already has this key")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSSHKeyAdded, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "ssh_key", TargetID: added.ID.String(),
			Details: map[string]string{"project": a.Name, "name": name, "type": key.Type, "fingerprint": key.Fingerprint},
		})
		if err != nil {
			return err
		}
		return h.accountChanged(ctx, tx, q, accountID, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "add the SSH key", err)
	}
	rows, err := s.store.Queries().ListSshKeys(ctx, db.ListSshKeysParams{AccountID: &accountID})
	if err != nil {
		return nil, s.fail(ctx, "list SSH keys", err)
	}
	for _, r := range rows {
		if r.ID == added.ID {
			return &hostingv1.AddSshKeyResponse{Key: sshKeyMessage(r)}, nil
		}
	}
	return nil, errNoSSHKey
}

func (h sshKeyHandler) RemoveSshKey(ctx context.Context, req *hostingv1.RemoveSshKeyRequest) (*hostingv1.RemoveSshKeyResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the SSH key ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		return s.removeKey(ctx, tx, q, id, p.UserID, &ip)
	})
	if err != nil {
		return nil, s.fail(ctx, "remove the SSH key", err)
	}
	return &hostingv1.RemoveSshKeyResponse{}, nil
}

// removeKey removes an SSH key from its project, in q's transaction.
func (s *Service) removeKey(ctx context.Context, tx pgx.Tx, q *db.Queries, id, by uuid.UUID, ip *netip.Addr) error {
	now := s.cfg.Now()
	k, err := q.GetSshKey(ctx, id)
	if store.IsNotFound(err) {
		return errNoSSHKey
	}
	if err != nil {
		return err
	}
	a, err := lockProject(ctx, q, k.AccountID)
	if err != nil {
		return err
	}
	if _, err := q.DeleteSshKey(ctx, id); store.IsNotFound(err) {
		return errNoSSHKey
	} else if err != nil {
		return err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionSSHKeyRemoved, ActorUserID: &by, ActorIP: ip,
		TargetType: "ssh_key", TargetID: id.String(),
		Details: map[string]string{"project": a.Name, "name": k.Name, "type": k.Type, "fingerprint": k.Fingerprint},
	})
	if err != nil {
		return err
	}
	return sshKeyHandler{s}.accountChanged(ctx, tx, q, k.AccountID, now)
}

// RemoveKeys removes the SSH keys of somebody who goes from their projects, in
// q's transaction.
func (s *Service) RemoveKeys(ctx context.Context, tx pgx.Tx, q *db.Queries, keys []uuid.UUID, by uuid.UUID, ip *netip.Addr) error {
	for _, id := range keys {
		if err := s.removeKey(ctx, tx, q, id, by, ip); err != nil {
			return err
		}
	}
	return nil
}

// accountChanged gives the account a new generation, so that its server
// applies its keys, and publishes the change, in q's transaction.
func (h sshKeyHandler) accountChanged(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
	if err := q.BumpHostingAccount(ctx, db.BumpHostingAccountParams{ID: id, Now: now}); err != nil {
		return err
	}
	return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}

// accountSSHKeys is what the account's server needs of its keys.
func accountSSHKeys(rows []db.ListAccountSshKeysRow) []*agentv1.SshKey {
	keys := make([]*agentv1.SshKey, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, &agentv1.SshKey{Type: r.Type, PublicKey: r.PublicKey, Name: r.Name})
	}
	return keys
}
