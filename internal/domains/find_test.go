// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"slices"
	"strings"
	"testing"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

func TestReadName(t *testing.T) {
	for text, want := range map[string]Entered{
		"tulips":                               {"tulips", "", false},
		" Tulips ":                             {"tulips", "", false},
		"tulips.com":                           {"tulips", "com", false},
		"TULIPS.COM.":                          {"tulips", "com", false},
		"https://www.tulips.co.uk/shop?a=b.de": {"tulips", "co.uk", false},
		"http://tulips.com:8080/":              {"tulips", "com", false},
		"anna@tulips.de":                       {"tulips", "de", false},
		"shop.annas.tulips.de":                 {"tulips", "de", false},
		"tulips.xyz":                           {"tulips", "xyz", false},
		"Anna's Tulips":                        {"annastulips", "", true},
		"Müller & Söhne":                       {"muellerandsoehne", "", true},
		"müller.de":                            {"mueller", "de", true},
		"Straße":                               {"strasse", "", true},
		"café-crème":                           {"cafe-creme", "", true},
		"-tulips-":                             {"tulips", "", true},
		"tu--lips":                             {"tulips", "", true},
		"tul--ips":                             {"tul--ips", "", false},
		"xn--mller-kva.de":                     {"", "de", true},
		"花":                                    {"", "", true},
		"":                                     {"", "", false},
		"...":                                  {"", "", false},
		"/":                                    {"", "", false},
		"com":                                  {"com", "", false},
		"<script>alert(1)</script>":            {"scriptalert1", "", true},
		strings.Repeat("a", 80):                {strings.Repeat("a", 63), "", true},
	} {
		got := ReadName(text)
		if got != want {
			t.Errorf("%q is read as %+v, and not %+v", text, got, want)
		}
		if got.Label != "" && !labelLike.MatchString(got.Label) {
			t.Errorf("%q becomes %q, which no registry takes", text, got.Label)
		}
	}
}

// sells has some endings on sale, each for 16.90 euros.
func (h *harness) sells(names ...string) {
	h.t.Helper()
	h.add("", names...)
	for _, n := range names {
		id := h.endings()[n].GetId()
		h.ok(h.price(true, &domainv1.SetTldPricesRequest_New{TldId: id, Year: euros(16_90)}))
		h.ok(h.sell(true, id))
	}
}

// TestFree: an answer is kept for a minute, a registrar who does not answer keeps nobody from the
// other one, and nobody learns from the log what was looked for.
func TestFree(t *testing.T) {
	h := newHarness(t)
	h.both()
	h.sells("com", "de", "eu") // com and eu at OpenSRS, de at Openprovider
	h.opensrs.World.Set(func(w *registrartest.World) { w.Put("tulips.com", registrartest.Elsewhere{}); w.Premium("tulips.eu") })
	sold, err := h.s.Sold(t.Context(), h.st.Queries(), h.first(), false)
	h.ok(err)
	want := func(when string, all ...registrar.Free) {
		t.Helper()
		if got := h.s.Free(t.Context(), "tulips", sold); !slices.Equal(got, all) {
			t.Errorf("%s: %v, and not %v", when, got, all)
		}
	}
	calls := func() int { return h.openprovider.World.Asked("check") + h.opensrs.World.Asked("check") }
	want("at first", registrar.IsTaken, registrar.IsFree, registrar.IsPremium)
	before := calls()
	h.openprovider.World.Set(func(w *registrartest.World) { w.Put("tulips.de", registrartest.Elsewhere{}) })
	want("a moment later", registrar.IsTaken, registrar.IsFree, registrar.IsPremium)
	if calls() != before {
		t.Errorf("the registrars were asked again after a moment")
	}
	h.now = h.now.Add(foundFor)
	want("after a minute", registrar.IsTaken, registrar.IsTaken, registrar.IsPremium)
	h.now = h.now.Add(foundFor)
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	want("with OpenSRS down", registrar.IsUnknown, registrar.IsTaken, registrar.IsUnknown)
	h.now = h.now.Add(foundFor)
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(true) })
	want("with both down", registrar.IsUnknown, registrar.IsUnknown, registrar.IsUnknown)
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(false) })
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(false) })
	want("a moment after that", registrar.IsTaken, registrar.IsTaken, registrar.IsPremium)
	if log := h.logged.String(); strings.Contains(log, "tulips") || !strings.Contains(log, "openprovider") {
		t.Errorf("the log says %s", log)
	}
	// Those of an account for trying out are for the staff.
	h.exec(`UPDATE registrars SET trial = true WHERE kind = 'opensrs'`)
	if sold, err = h.s.Sold(t.Context(), h.st.Queries(), h.first(), false); err != nil || len(sold) != 1 {
		t.Errorf("customers see %d endings, %v", len(sold), err)
	}
	if sold, err = h.s.Sold(t.Context(), h.st.Queries(), h.first(), true); err != nil || len(sold) != 3 {
		t.Errorf("the staff see %d endings, %v", len(sold), err)
	}
	h.exec(`UPDATE registrars SET problem = 'x', problem_since = now()`)
	if sold, err = h.s.Sold(t.Context(), h.st.Queries(), h.first(), true); err != nil || len(sold) != 0 {
		t.Errorf("with a problem, %d endings are on sale, %v", len(sold), err)
	}
}

func TestAgreementFor(t *testing.T) {
	com, de := AgreementFor(kindOpenSRS, "com", "de"), AgreementFor(kindOpenprovider, "de", "de")
	if !com.Rights || com.Registry != "" || !strings.Contains(com.Registrar, "Tucows") || de.Rights || !strings.HasSuffix(de.Registry, "_DE.pdf") || AgreementFor(kindOpenprovider, "de", "en").Registry == de.Registry {
		t.Errorf("%+v, %+v", com, de)
	}
	// Whatever is sold of the countries has a link to their registry.
	for _, e := range ofCountries {
		if !strings.HasPrefix(AgreementFor(kindOpenprovider, e, "en").Registry, "https://") {
			t.Errorf(".%s has no terms of its registry", e)
		}
	}
}
