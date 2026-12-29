// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"
	"google.golang.org/protobuf/types/known/timestamppb"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Those from whom the host takes nothing (ADR-0052, decision 7).

// maxReason is how long a reason can be.
const maxReason = 300

var (
	unwelcomeKinds = map[shopv1.UnwelcomeKind]string{
		shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL: "email", shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN: "domain", shopv1.UnwelcomeKind_UNWELCOME_KIND_NETWORK: "network", shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD: "card",
	}
	addressLike = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	domainLike  = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9][a-z0-9-]*$`)
	// everybodys are domains at which a great many people have their address.
	everybodys = []string{"gmail.com", "googlemail.com", "outlook.com", "hotmail.com", "live.com", "yahoo.com", "icloud.com", "me.com", "gmx.de", "gmx.net", "gmx.at", "web.de", "t-online.de", "freenet.de", "aol.com", "proton.me", "protonmail.com", "posteo.de", "mail.com", "orange.fr", "free.fr", "libero.it"}
)

func kindOf(name string) shopv1.UnwelcomeKind {
	for k, n := range unwelcomeKinds {
		if n == name {
			return k
		}
	}
	return shopv1.UnwelcomeKind_UNWELCOME_KIND_UNSPECIFIED
}

// networkOf is from where somebody ordered: one address, or with IPv6 all that one connection has.
func networkOf(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

// knownBy is by what an order's owner can be known again.
func knownBy(o db.Order) map[shopv1.UnwelcomeKind]string {
	out := map[shopv1.UnwelcomeKind]string{}
	if b, err := buyerOf(o); err == nil && b.GetEmail() != "" {
		out[shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL] = strings.ToLower(b.GetEmail())
		if _, domain, ok := strings.Cut(strings.ToLower(b.GetEmail()), "@"); ok && !slices.Contains(everybodys, domain) {
			out[shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN] = domain
		}
	}
	if o.Ip != nil {
		out[shopv1.UnwelcomeKind_UNWELCOME_KIND_NETWORK] = networkOf(*o.Ip)
	}
	if o.CardID != "" {
		out[shopv1.UnwelcomeKind_UNWELCOME_KIND_CARD] = o.CardID
	}
	return out
}

// unwelcomeValue checks what somebody entered, and writes it as it is compared.
func unwelcomeValue(kind shopv1.UnwelcomeKind, text string) (string, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	switch kind {
	case shopv1.UnwelcomeKind_UNWELCOME_KIND_EMAIL:
		if !addressLike.MatchString(text) || len(text) > 254 {
			return "", form.Invalid("enter an email address, such as mallory@example.com")
		}
		return text, nil
	case shopv1.UnwelcomeKind_UNWELCOME_KIND_DOMAIN:
		text = strings.TrimPrefix(text, "@")
		if !domainLike.MatchString(text) || len(text) > 253 {
			return "", form.Invalid("enter the domain of the email addresses, such as example.com")
		}
		if suffix, _ := publicsuffix.PublicSuffix(text); suffix == text {
			return "", form.Invalid("anybody can have an address below %s", text)
		}
		if slices.Contains(everybodys, text) {
			return "", form.Invalid("very many people have an address at %s. Enter single addresses instead", text)
		}
		return text, nil
	case shopv1.UnwelcomeKind_UNWELCOME_KIND_NETWORK:
		if ip, err := netip.ParseAddr(text); err == nil {
			return networkOf(ip), nil
		}
		p, err := netip.ParsePrefix(text)
		if err != nil {
			return "", form.Invalid("enter an address such as 203.0.113.7, or a network such as 203.0.113.0/24")
		}
		if p.Addr().Is4() && p.Bits() < 16 || p.Addr().Is6() && p.Bits() < 32 {
			return "", form.Invalid("this network is so large that it has whole countries in it. Enter a smaller one")
		}
		return p.Masked().String(), nil
	}
	return "", form.Invalid("a card can only be added with its order")
}

// saveUnwelcome adds somebody to the list of a seller, for a year or for good.
func (s *Service) saveUnwelcome(ctx context.Context, q *db.Queries, seller uuid.UUID, by form.Caller, kind shopv1.UnwelcomeKind, value, reason, order string, forGood bool) (db.Unwelcome, error) {
	now := s.now()
	p := db.SaveUnwelcomeParams{SellerID: seller, Kind: unwelcomeKinds[kind], Value: value, Reason: reason, OrderNumber: order, Now: now, By: &by.User}
	if !forGood {
		end := now.AddDate(1, 0, 0)
		p.EndsAt = &end
	}
	u, err := q.SaveUnwelcome(ctx, p)
	if err != nil {
		return u, err
	}
	return u, by.Record(ctx, q, audit.ActionUnwelcomeAdded, "unwelcome", u.ID, now, map[string]string{"kind": u.Kind, "value": u.Value, "reason": reason, "until": untilText(u.EndsAt)})
}

func untilText(at *time.Time) string {
	if at == nil {
		return "for good"
	}
	return at.Format(time.DateOnly)
}

func unwelcomeMessage(u db.Unwelcome, by string) *shopv1.Unwelcome {
	out := &shopv1.Unwelcome{Id: u.ID.String(), Kind: kindOf(u.Kind), Value: u.Value, Reason: u.Reason, OrderNumber: u.OrderNumber, CreatedAt: timestamppb.New(u.CreatedAt), CreatedBy: by}
	if u.EndsAt != nil {
		out.EndsAt = timestamppb.New(*u.EndsAt)
	}
	return out
}

// ListUnwelcome implements the OrderService.
func (s *Service) ListUnwelcome(ctx context.Context, _ *shopv1.ListUnwelcomeRequest) (*shopv1.ListUnwelcomeResponse, error) {
	q := s.store.Queries()
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListUnwelcome(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list those from whom nothing is taken", err)
	}
	out := &shopv1.ListUnwelcomeResponse{}
	for _, r := range rows {
		out.Unwelcome = append(out.Unwelcome, unwelcomeMessage(r.Unwelcome, r.ByName))
	}
	return out, nil
}

// AddUnwelcome implements the OrderService.
func (s *Service) AddUnwelcome(ctx context.Context, req *shopv1.AddUnwelcomeRequest) (*shopv1.AddUnwelcomeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	value, err := unwelcomeValue(req.GetKind(), req.GetValue())
	if err != nil {
		return nil, err
	}
	reason, err := form.Line("the reason", req.GetReason(), 0, maxReason)
	if err != nil {
		return nil, err
	}
	var u db.Unwelcome
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.AskedID(ctx, q)
		if err != nil {
			return err
		}
		u, err = s.saveUnwelcome(ctx, q, seller, by, req.GetKind(), value, reason, "", req.GetForGood())
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "add somebody from whom nothing is taken", err)
	}
	return &shopv1.AddUnwelcomeResponse{Unwelcome: unwelcomeMessage(u, "")}, nil
}

// RemoveUnwelcome implements the OrderService.
func (s *Service) RemoveUnwelcome(ctx context.Context, req *shopv1.RemoveUnwelcomeRequest) (*shopv1.RemoveUnwelcomeResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	gone := connect.NewError(connect.CodeNotFound, "this is not on the list any more")
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, gone
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		u, err := q.DeleteUnwelcome(ctx, id)
		if store.IsNotFound(err) {
			return gone
		}
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionUnwelcomeRemoved, "unwelcome", u.ID, s.now(), map[string]string{"kind": u.Kind, "value": u.Value})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove somebody from whom nothing is taken", err)
	}
	return &shopv1.RemoveUnwelcomeResponse{}, nil
}
