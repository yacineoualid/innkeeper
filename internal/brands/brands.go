// SPDX-License-Identifier: AGPL-3.0-only

// Package brands is how the host looks to some of its customers: a name, an address for the
// panel, and more (ADR-0067). Every customer belongs to one brand, and every account of a person.
// The first brand is the installation itself.
//
// Which brand a request is about comes from the address that the browser came to, and from
// nothing that a request says. The control plane puts it into the request's context once (Book.At),
// and Here returns it. Jobs have no address: they ask for the brand of a customer or a person.
package brands

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// First is the ID of the first brand, in every installation.
var First = uuid.MustParse("00000000-0000-4000-8000-000000000001")

// Brand is one of them.
type Brand struct {
	ID uuid.UUID
	// Seller is who sells at its address, and writes the bills of its customers (ADR-0069).
	Seller uuid.UUID
	// Name is what customers know the host by. It is empty only for the first one, before
	// anybody has said who the host is.
	Name string
	// URL is the address of its panel, without a slash at its end; Host is the name in it.
	URL, Host string
	// Email is where its customers write to; empty if it is where those of the first one do.
	Email string
	// Color is the one from which its look is made; empty for our own.
	Color string
	// SaysInnkeeper has a line at the foot of its pages say what runs them.
	SaysInnkeeper bool
	// ShopOpen has the shop open at its address, too, while it is open. Of the first one, it says
	// nothing: that is where the shop is.
	ShopOpen bool
	// OfReseller is for the name of a reseller (ADR-0068): the host sells nothing at its address. Sells is
	// whether anybody does (ADR-0069).
	OfReseller, Sells bool
	// Logo is for a light ground, LogoDark for a dark one, and Icon a square; nil without one.
	Logo, LogoDark, Icon *Picture
}

// Picture is one that Innkeeper has written.
type Picture struct {
	ID            uuid.UUID
	Width, Height int
}

// IsFirst reports whether it is the installation itself.
func (b Brand) IsFirst() bool { return b.ID == First || b.ID == uuid.Nil }

type here struct{}

// With returns a context for something that happens at the address of a brand.
func With(ctx context.Context, b Brand) context.Context { return context.WithValue(ctx, here{}, b) }

// Here returns the brand at whose address something happens. In a job, or a test that says nothing
// of it, that is the first one, without its address.
func Here(ctx context.Context) Brand {
	b, _ := ctx.Value(here{}).(Brand)
	b.ID = cmp.Or(b.ID, First)
	return b
}

// Book knows all brands.
type Book struct {
	store *store.Store
	url   string
	log   *slog.Logger
	all   atomic.Pointer[[]Brand]
}

// NewBook returns the brands of an installation whose own panel is at publicURL.
func NewBook(st *store.Store, publicURL string, log *slog.Logger) *Book {
	return &Book{store: st, url: strings.TrimRight(publicURL, "/"), log: log}
}

// named says whether the panel of the installation is at a name, where the edge serves it. Without one,
// the control plane serves it alone, at a port of its own, and there is nobody who could serve others.
func (b *Book) named() bool {
	u, err := url.Parse(b.url)
	if err != nil || u.Scheme != "https" || u.Port() != "" || !strings.Contains(u.Hostname(), ".") {
		return false
	}
	_, err = netip.ParseAddr(u.Hostname())
	return err != nil
}

// Reload reads the brands anew, after something of them has changed.
func (b *Book) Reload(ctx context.Context) error {
	all, err := b.All(ctx, b.store.Queries())
	if err != nil {
		return err
	}
	b.all.Store(&all)
	return nil
}

// Subscribers have the brands read anew when the wizard, or an unattended installation, chose a
// colour.
func (b *Book) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "brands-reload", Types: []string{setup.EventChanged}, Handle: func(ctx context.Context, _ jobs.Event) error { return b.Reload(ctx) }}}
}

// All returns the brands as they are now, the first one first.
func (b *Book) All(ctx context.Context, q *db.Queries) ([]Brand, error) {
	rows, err := q.KnownBrands(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the brands: %w", err)
	}
	pictures, err := q.PicturesOfBrands(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the pictures of the brands: %w", err)
	}
	all := make([]Brand, len(rows))
	for i, r := range rows {
		all[i] = b.brand(r.ID, r.Name, r.Host, r.Email)
		all[i].Color, all[i].SaysInnkeeper, all[i].ShopOpen = r.Color, r.SaysInnkeeper, r.ShopOpen
		all[i].OfReseller, all[i].Sells, all[i].Seller = r.ResellerID != nil, r.Sells, r.SellerID
		for _, p := range pictures {
			if p.BrandID != r.ID {
				continue
			}
			it := &Picture{p.ID, int(p.Width), int(p.Height)}
			switch p.Kind {
			case kindLogo:
				all[i].Logo = it
			case kindLogoDark:
				all[i].LogoDark = it
			case kindIcon:
				all[i].Icon = it
			}
		}
	}
	return all, nil
}

// Get returns the brand with an ID as it is now, or the first if there is none any more. Whoever is
// in a transaction asks with that: a second connection for each would leave nobody any.
func (b *Book) Get(ctx context.Context, q *db.Queries, id uuid.UUID) (Brand, error) {
	all, err := b.All(ctx, q)
	if err != nil {
		return Brand{}, err
	}
	return Pick(all, id), nil
}

// Pick returns the one of all brands with an ID, or the first if there is none any more.
func Pick(all []Brand, id uuid.UUID) Brand {
	for _, x := range all {
		if x.ID == id {
			return x
		}
	}
	return all[0]
}

func (b *Book) brand(id uuid.UUID, name string, host *string, email string) Brand {
	out := Brand{ID: id, Name: name, Email: email, URL: b.url}
	if host != nil {
		out.URL = "https://" + *host
	}
	if u, err := url.Parse(out.URL); err == nil {
		out.Host = strings.ToLower(u.Hostname())
	}
	return out
}

// known returns the brands as they were read last: every request asks for them, and whoever changes
// them reads them anew. If nobody could read them, there is the first.
func (b *Book) known(ctx context.Context) []Brand {
	if all := b.all.Load(); all != nil {
		return *all
	}
	if err := b.Reload(ctx); err != nil {
		b.log.ErrorContext(ctx, "could not read the brands", "error", err)
		return []Brand{b.brand(First, "", nil, "")}
	}
	return *b.all.Load()
}

// At returns the context for a request that came to an address, as its header Host says. The edge
// passes on only what is for one of the brands. Whoever comes another way, such as a program on this
// server, is at the first.
func (b *Book) At(ctx context.Context, hostport string) context.Context {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	all := b.known(ctx)
	for _, x := range all[1:] {
		if x.Host == host {
			return With(ctx, x)
		}
	}
	return With(ctx, all[0])
}

// OfCustomer returns the brand of a customer; with uuid.Nil, or for one that is gone, the first.
func (b *Book) OfCustomer(ctx context.Context, q *db.Queries, customer uuid.UUID) (Brand, error) {
	return b.of(ctx, q, customer, q.BrandOfCustomer)
}

// OfUser returns the brand that somebody's account belongs to.
func (b *Book) OfUser(ctx context.Context, q *db.Queries, user uuid.UUID) (Brand, error) {
	return b.of(ctx, q, user, q.BrandOfUser)
}

func (b *Book) of(ctx context.Context, q *db.Queries, id uuid.UUID, ask func(context.Context, uuid.UUID) (uuid.UUID, error)) (Brand, error) {
	brand := First
	if id != uuid.Nil {
		theirs, err := ask(ctx, id)
		if err != nil && !store.IsNotFound(err) {
			return Brand{}, fmt.Errorf("read whose brand it is: %w", err)
		}
		if err == nil {
			brand = theirs
		}
	}
	return b.Get(ctx, q, brand)
}
