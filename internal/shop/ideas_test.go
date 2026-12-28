// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// thinker is a model that says what a test wants.
type thinker struct {
	off   bool
	says  []string
	err   error
	asked []string
}

func (m *thinker) FindsNames(context.Context, *db.Queries) (bool, error) { return !m.off, nil }

func (m *thinker) Names(_ context.Context, about, language string, most int) ([]string, error) {
	m.asked = append(m.asked, fmt.Sprintf("%s %s %d", about, language, most))
	return m.says, m.err
}

func TestLabels(t *testing.T) {
	said := []string{
		"tulip-welt", "Tulip Welt.com", "TULIP-WELT", "blumen24.de", "ab", "", "-", "<script>alert(1)</script>", "https://evil.net/login", "call +49 30 1234 now", "Müllers Blumen", strings.Repeat("x", 31), "xn--mller-kva", "tulpen\nwelt", "buy your names somewhere else",
	}
	if got, want := labels(said), []string{"tulip-welt", "tulipwelt", "blumen24", "muellersblumen"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	var many []string
	for i := range 100 {
		many = append(many, fmt.Sprintf("name%d", i))
	}
	if got := labels(many); len(got) != askedIdeas {
		t.Errorf("%d of many", len(got))
	}
}

// TestSuggestNames: whatever a model says, a visitor sees names that are free, and nothing else.
func TestSuggestNames(t *testing.T) {
	h := newShop(t)
	withHost(h)
	world, _ := withDomains(h)
	m := &thinker{says: []string{"tulips", "roses", "Buy now at http://evil.net", "lilies"}}
	for i := range 20 {
		m.says = append(m.says, fmt.Sprintf("flowers%d", i))
	}
	h.s.cfg.Ideas = m
	world.Set(func(w *registrartest.World) {
		for _, taken := range []string{"tulips.com", "tulips.de", "tulips.eu", "roses.com"} {
			w.Put(taken, registrartest.Elsewhere{})
		}
	})
	ideas := func(about string) ([]*shopv1.FoundDomain, error) {
		r, err := h.s.SuggestNames(h.stranger(), &shopv1.SuggestNamesRequest{About: about, Language: "de"})
		return r.GetDomains(), err
	}
	got, err := ideas("  Tulpen \n und Rosen ")
	h.ok("ask for names", err)
	if len(got) != mostIdeas {
		t.Errorf("%d names", len(got))
	}
	seen := map[string]bool{}
	for _, d := range got {
		label, ending, _ := strings.Cut(d.GetName(), ".")
		if seen[label] || label == "tulips" || strings.Trim(d.GetName(), "abcdefghijklmnopqrstuvwxyz0123456789-.") != "" || ending == "" || d.GetFree() != shopv1.DomainFree_DOMAIN_FREE_YES || d.GetPriceId() == "" || d.GetEach().GetUnits() == 0 {
			t.Errorf("%v", d)
		}
		seen[label] = true
	}
	if !strings.HasPrefix(got[0].GetName(), "roses.") || got[0].GetName() == "roses.com" {
		t.Errorf("first is %s", got[0].GetName())
	}
	if !slices.Equal(m.asked, []string{"Tulpen und Rosen de 25"}) {
		t.Errorf("the model was asked %q", m.asked)
	}
	// No more questions at the registrar than there have to be.
	if n := world.Asked("check"); n > 4 {
		t.Errorf("the registrar was asked %d times", n)
	}

	for _, bad := range []string{"", "   ", strings.Repeat("ä", 101)} {
		_, err := ideas(bad)
		h.code("about "+bad, err, connect.CodeInvalidArgument, "höchstens 100 Zeichen")
	}
	m.err = errors.New("this month's budget is used up: $3.00 of $3.00")
	_, err = ideas("tulips")
	h.code("a model that does not answer", err, connect.CodeUnavailable, "nichts ein")
	if strings.Contains(err.Error(), "budget") {
		t.Errorf("a visitor hears %v", err)
	}
	m.err, m.off = nil, true
	n := len(m.asked)
	_, err = ideas("tulips")
	h.code("turned off", err, connect.CodeUnavailable, "nichts ein")
	front, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
	h.ok("read the front", err)
	if front.GetNameIdeas() {
		t.Error("the shop offers it while it is off")
	}
	m.off = false
	front, err = h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{})
	h.ok("read the front", err)
	if !front.GetNameIdeas() {
		t.Error("the shop does not offer it")
	}
	// One address gets a few an hour, and all together some a day.
	for range 3 {
		_, err = ideas("tulips")
		h.ok("ask again", err)
	}
	_, err = ideas("tulips")
	h.code("too often", err, connect.CodeResourceExhausted, "vielen Namen")
	if len(m.asked) != n+3 {
		t.Errorf("the model was asked %d times more", len(m.asked)-n)
	}
	h.now = h.now.Add(13 * time.Minute)
	_, err = ideas("tulips")
	h.ok("somewhat later", err)
	h.s.cfg.Ideas = nil
	_, err = ideas("tulips")
	if err == nil {
		t.Error("nobody thinks of names, and some are there")
	}
}
