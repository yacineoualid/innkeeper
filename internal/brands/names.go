// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A brand can have names of its own for the name servers here (ADR-0067, decision 20): the same
// servers, which its customers read at their registrar.

const maxNames = 13 // as many as a domain can have, says RFC 1035

func checkNames(in []string) ([]string, error) {
	var out []string
	for _, n := range in {
		if strings.TrimSpace(n) == "" {
			continue
		}
		host, err := site.CleanHost(strings.TrimSpace(n))
		if err != nil || strings.Count(host, ".") < 2 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "enter full names, such as ns1.example.net and ns2.example.net")
		}
		if slices.Contains(out, host) {
			return nil, connect.NewError(connect.CodeInvalidArgument, host+" is there twice")
		}
		out = append(out, host)
	}
	if len(out) == 1 || len(out) > maxNames {
		return nil, connect.NewError(connect.CodeInvalidArgument, "enter at least two names, and at most 13: registries want two")
	}
	return out, nil
}

// LookAtNameServers implements the BrandService.
func (s *Service) LookAtNameServers(ctx context.Context, req *brandv1.LookAtNameServersRequest) (*brandv1.LookAtNameServersResponse, error) {
	names, err := checkNames(req.GetNames())
	if err != nil {
		return nil, err
	}
	out := &brandv1.LookAtNameServersResponse{}
	if out.Names, err = s.cfg.Domains.LookAtNames(ctx, s.store.Queries(), names); err != nil {
		return nil, s.fail(ctx, "look where the names of name servers lead", err)
	}
	return out, nil
}

// SetNameServers implements the BrandService.
func (s *Service) SetNameServers(ctx context.Context, req *brandv1.SetNameServersRequest) (*brandv1.SetNameServersResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoBrand
	}
	if id == First {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the name servers of the first brand are in the settings of the installation, under Server identity")
	}
	names, err := checkNames(req.GetNames())
	if err != nil {
		return nil, err
	}
	if len(names) > 0 {
		all, err := s.cfg.Domains.LookAtNames(ctx, s.store.Queries(), names)
		if err != nil {
			return nil, s.fail(ctx, "look where the names of name servers lead", err)
		}
		for _, n := range all {
			if !n.GetLeadsThere() {
				return nil, connect.NewError(connect.CodeFailedPrecondition, n.GetName()+" does not lead to "+strings.Join(n.GetAddresses(), " and ")+" yet: enter that where the DNS of its domain is")
			}
		}
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		b, err := q.LockBrand(ctx, id)
		if store.IsNotFound(err) {
			return errNoBrand
		}
		if err != nil || slices.Equal(b.NameServers, names) {
			return err
		}
		if err := q.SetBrandNameServers(ctx, db.SetBrandNameServersParams{ID: id, Names: append([]string{}, names...), Now: s.cfg.Now()}); err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionBrandNameServers, id, map[string]string{"name": b.Name, "name_servers": strings.Join(names, " ")}); err != nil {
			return err
		}
		return s.cfg.Events.Publish(ctx, tx, jobs.Event{Type: EventChanged, Subject: id.String()})
	})
	var b *brandv1.Brand
	if err == nil {
		b, err = s.message(ctx, id)
	}
	if err != nil {
		return nil, s.fail(ctx, "change the name servers of a brand", err)
	}
	return &brandv1.SetNameServersResponse{Brand: b}, nil
}
