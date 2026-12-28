// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What is asked besides the questions of whoever runs the servers (ADR-0056).
const (
	kindDraft     = "draft"
	kindFirstLook = "first_look"
	kindSummary   = "summary"
	kindHelpPage  = "help_page"
	kindNames     = "names"
)

// maxWriting is how long the host's words about how they write may be.
const maxWriting = 2_000

func (c *current) usesProto() *aiv1.AiUses {
	out := &aiv1.AiUses{AtDesk: c.set.AtDesk, FirstLook: c.set.FirstLook, ShopNames: c.set.ShopNames, OwnShare: c.set.OwnShare, AllowedBy: c.set.AllowedBy, Writing: c.set.Writing}
	if c.set.AllowedAt != nil {
		out.AllowedAt = timestamppb.New(*c.set.AllowedAt)
	}
	return out
}

// SetAiUses says what the model may do besides answering whoever runs the servers.
func (s *Service) SetAiUses(ctx context.Context, req *aiv1.SetAiUsesRequest) (*aiv1.SetAiUsesResponse, error) {
	who, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	uses := req.GetUses()
	if uses.GetOwnShare() < 0 || uses.GetOwnShare() > most {
		return nil, invalid("the share is between $0 and $100,000 a month")
	}
	writing := strings.TrimSpace(strings.ReplaceAll(uses.GetWriting(), "\r\n", "\n"))
	if utf8.RuneCountInString(writing) > maxWriting || !utf8.ValidString(writing) || strings.ContainsRune(writing, 0) {
		return nil, invalid("how you write is at most %d characters", maxWriting)
	}
	var ai *aiv1.Ai
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockAiSettings(ctx); err != nil {
			return err
		}
		c, err := s.current(ctx, q)
		if err != nil {
			return err
		}
		tickets := uses.GetAtDesk() || uses.GetFirstLook()
		if c.noProvider && (tickets || uses.GetShopNames()) {
			return connect.NewError(connect.CodeFailedPrecondition, c.missing)
		}
		p := db.SaveAiUsesParams{
			AtDesk: uses.GetAtDesk(), FirstLook: uses.GetFirstLook(), ShopNames: uses.GetShopNames(), OwnShare: uses.GetOwnShare(), Writing: writing,
			AllowedProvider: c.set.AllowedProvider, AllowedBaseUrl: c.set.AllowedBaseUrl, AllowedAt: c.set.AllowedAt, AllowedBy: c.set.AllowedBy,
		}
		if p.FirstLook {
			p.FirstLookSince = c.set.FirstLookSince
			if !c.set.FirstLook || p.FirstLookSince == nil {
				now := s.now()
				p.FirstLookSince = &now
			}
		}
		confirmed := false
		switch {
		case !tickets:
			// Whoever turns it on again says it again.
			p.AllowedProvider, p.AllowedBaseUrl, p.AllowedAt, p.AllowedBy = 0, "", nil, ""
		case c.set.AllowedAt == nil:
			if !req.GetContract() || !req.GetPrivacyNotice() {
				return connect.NewError(connect.CodeFailedPrecondition, "confirm first that you have a contract with the provider about your customers' data, and that your privacy notice names it")
			}
			now := s.now()
			p.AllowedProvider, p.AllowedBaseUrl, p.AllowedAt, p.AllowedBy = int32(c.provider.GetProvider()), c.base(), &now, who.Name
			confirmed = true
		}
		if err := q.SaveAiUses(ctx, p); err != nil {
			return err
		}
		var on []string
		for _, u := range []struct {
			on   bool
			name string
		}{{p.AtDesk, "support desk"}, {p.FirstLook, "new tickets"}, {p.ShopNames, "names in the shop"}} {
			if u.on {
				on = append(on, u.name)
			}
		}
		details := map[string]string{"uses": strings.Join(on, ", "), "own_share": Dollars(p.OwnShare)}
		if confirmed {
			details["confirmed"] = "contract, privacy notice"
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{
			Action: audit.ActionAiUsesChanged, ActorUserID: &who.UserID, ActorIP: from(ctx), TargetType: "installation", TargetID: "ai", Details: details,
		}); err != nil {
			return err
		}
		if c, err = s.current(ctx, q); err != nil {
			return err
		}
		ai, err = s.aiProto(ctx, q, c)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "save what the AI may do", err)
	}
	return &aiv1.SetAiUsesResponse{Ai: ai}, nil
}
