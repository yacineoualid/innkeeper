// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/registrar"
)

// Names for a domain, for whoever has no idea yet (ADR-0056, decisions 19 to 21). A visitor who is a stranger
// has a language model write something, and it stands on the host's page. So nothing of it does but names that a
// registrar says are free: letters, digits and hyphens.

const (
	maxAbout = 100
	// mostIdeas is how many names a visitor gets, and askedIdeas how many the model is asked for: many are taken.
	mostIdeas, askedIdeas = 12, 25
	// shortest and longest are how long a name of ours is, without its ending.
	shortest, longest = 3, 30
	// withEndings is with how many of the host's endings each is tried.
	withEndings = 2
	ideasWithin = 45 * time.Second
)

// SuggestNames implements the ShopService.
func (s *Service) SuggestNames(ctx context.Context, req *shopv1.SuggestNamesRequest) (*shopv1.SuggestNamesResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, req.GetLanguage(), err)
	}
	language, err := reads(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	about := strings.Join(strings.Fields(strings.ToValidUTF8(req.GetAbout(), "")), " ")
	if about == "" || utf8.RuneCountInString(about) > maxAbout || strings.ContainsRune(about, 0) {
		return nil, longAbout.in(language)
	}
	sold, err := s.sellsDomains(ctx, q, at)
	if err != nil {
		return nil, s.fail(ctx, "see whether domains are sold", err)
	}
	if !sold || s.cfg.Ideas == nil {
		return nil, notSold.in(language)
	}
	if on, err := s.cfg.Ideas.FindsNames(ctx, q); err != nil {
		return nil, s.fail(ctx, "see whether names are thought of", err)
	} else if !on {
		return nil, noIdeas.in(language)
	}
	if ok, _ := s.ideas.Allow(auth.PeerAddr(ctx)); !ok {
		return nil, manyNames.in(language)
	}
	if ok, _ := s.allIdeas.Allow(netip.IPv4Unspecified()); !ok {
		s.log.WarnContext(ctx, "names were thought of so often today that the shop holds that back")
		return nil, noIdeas.in(language)
	}
	ctx, cancel := context.WithTimeout(ctx, ideasWithin)
	defer cancel()
	said, err := s.cfg.Ideas.Names(ctx, about, language, askedIdeas)
	if err != nil {
		// Why, stands in the record of the AI. A visitor hears nothing of the host's budget.
		s.log.WarnContext(ctx, "no names were thought of", "problem", err)
		return nil, noIdeas.in(language)
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil {
		return nil, s.fail(ctx, "read the endings", err)
	}
	offers, err := s.domainOffers(ctx, q, at, nil, all)
	if err != nil {
		return nil, s.fail(ctx, "read what the endings cost", err)
	}
	all = slices.DeleteFunc(all, func(e domains.Sold) bool { return offers[e.Product.ID] == nil })
	var names []domains.Name
	for _, l := range labels(said) {
		for _, e := range all[:min(len(all), withEndings)] {
			names = append(names, domains.Name{Label: l, Sold: e})
		}
	}
	out, had := &shopv1.SuggestNamesResponse{}, map[string]bool{}
	for i, free := range s.cfg.Domains.FreeNames(ctx, names) {
		n := names[i]
		if free != registrar.IsFree || had[n.Label] || len(out.Domains) == mostIdeas {
			continue
		}
		had[n.Label] = true
		o := offers[n.Sold.Product.ID]
		out.Domains = append(out.Domains, &shopv1.FoundDomain{Name: n.String(), Free: frees[free], PriceId: o.GetPriceId(), Each: o.GetEach(), Asks: n.Sold.Asks()})
	}
	return out, nil
}

// likeName is a name as a model may write it: up to three words, and no other signs. So neither a sentence nor an
// address becomes one.
var likeName = regexp.MustCompile(`^[\p{L}\p{N}]+(?:[ -][\p{L}\p{N}]+){0,2}$`)

// labels are what can be names of what a model said, each once. An ending that it added is taken off.
func labels(said []string) []string {
	var out []string
	for _, n := range said[:min(len(said), 2*askedIdeas)] {
		n, _, _ = strings.Cut(strings.TrimSpace(n), ".")
		if !likeName.MatchString(n) {
			continue
		}
		l := domains.Label(n)
		if len(l) < shortest || len(l) > longest || slices.Contains(out, l) || len(out) == askedIdeas {
			continue
		}
		out = append(out, l)
	}
	return out
}
