// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Finding a name (ADR-0053, decisions 10 to 13). What somebody looks for is said to the registrar,
// and to nobody else: it is neither in the database nor in the log.

const (
	// PageOf is how many endings are asked about at once: as many as a registrar takes.
	PageOf = registrar.MostNames
	// foundFor is how long an answer holds, and mostFound how many are kept.
	foundFor, mostFound = time.Minute, 5000
	// findTimeout is how long a registrar has to answer.
	findTimeout = 8 * time.Second
	maxLabel    = 63
	// maxEntered is as much as anybody enters for a name.
	maxEntered = 300
)

// labelLike is what can stand before an ending: letters, digits, and hyphens between them.
var labelLike = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Entered is a name that somebody looks for.
type Entered struct {
	// Label is what comes before the ending, and Ending what comes after it, without the dot. Both
	// can be empty.
	Label, Ending string
	// Changed says that some letters cannot be in a name here, and were left out or are written in
	// another way.
	Changed bool
}

// inASCII writes letters as people do who have no key for them.
var inASCII = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "æ", "ae", "ø", "o", "œ", "oe", "ł", "l", "đ", "d", "ð", "d", "þ", "th", "&", "and")

// ReadName reads a name as people enter it: a word or some, a domain, or the address of a page or
// of a mailbox. Names with other letters than those of English, such as ü, are not sold yet: the
// registries want more for them, each in its way.
func ReadName(text string) Entered {
	text = strings.ToLower(strings.TrimSpace(text))
	if len(text) > maxEntered {
		text = strings.ToValidUTF8(text[:maxEntered], "")
	}
	if _, rest, ok := strings.Cut(text, "://"); ok {
		text = rest
	}
	if i := strings.IndexAny(text, "/?#"); i >= 0 {
		text = text[:i]
	}
	if _, host, ok := strings.Cut(text, "@"); ok {
		text = host
	}
	if host, port, ok := strings.Cut(text, ":"); ok && strings.Trim(port, "0123456789") == "" {
		text = host
	}
	text = strings.Trim(strings.TrimPrefix(text, "www."), ". ")
	var out Entered
	if strings.Contains(text, ".") && !strings.ContainsFunc(text, unicode.IsSpace) {
		// Of shop.tulips.co.uk, it is tulips.co.uk that somebody can have.
		if own, err := publicsuffix.EffectiveTLDPlusOne(text); err == nil {
			text = own
		}
		text, out.Ending, _ = strings.Cut(text, ".")
	}
	out.Label = label(text)
	out.Changed = out.Label != text
	return out
}

// label makes of a text what can stand before an ending. Empty if nothing is left.
func label(text string) string {
	if strings.HasPrefix(text, "xn--") {
		return "" // other letters, written in ASCII
	}
	text = norm.NFD.String(inASCII.Replace(norm.NFC.String(text)))
	text = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, text)
	text = strings.Trim(text, "-")
	text = strings.TrimRight(text[:min(len(text), maxLabel)], "-")
	// Only names with other letters have two hyphens there.
	if len(text) > 3 && text[2:4] == "--" {
		text = text[:2] + strings.TrimLeft(text[2:], "-")
	}
	return text
}

// Label makes of a text what can stand before an ending, or returns "" if nothing of it can.
func Label(text string) string { return label(strings.ToLower(strings.TrimSpace(text))) }

// Sold is an ending that somebody can order now.
type Sold struct {
	Ending    db.DomainEnding
	Product   db.Product
	Registrar db.Registrar
}

// Sold returns the endings that a seller has on sale, in the order in which people see them. Those of an
// account for trying out are only for the staff.
func (s *Service) Sold(ctx context.Context, q *db.Queries, seller uuid.UUID, staff bool) ([]Sold, error) {
	rows, err := q.EndingsOnSale(ctx, db.EndingsOnSaleParams{SellerID: seller, Staff: staff})
	if err != nil {
		return nil, err
	}
	out := make([]Sold, len(rows))
	for i, r := range rows {
		out[i] = Sold{Ending: r.DomainEnding, Product: r.Product, Registrar: r.Registrar}
	}
	return out, nil
}

// answers are what the registrars said a moment ago.
type answers struct {
	mu  sync.Mutex
	all map[string]answer
}

type answer struct {
	free registrar.Free
	at   time.Time
}

func (a *answers) get(key string, now time.Time) (registrar.Free, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	got, ok := a.all[key]
	return got.free, ok && now.Sub(got.at) < foundFor
}

func (a *answers) put(key string, free registrar.Free, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.all == nil || len(a.all) >= mostFound {
		a.all = map[string]answer{}
	}
	a.all[key] = answer{free, now}
}

// drop forgets what was said of a name: it is somebody's now.
func (a *answers) drop(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.all, key)
}

// Free asks whether somebody can have a label with each of some endings, and returns the answers in
// their order. A registrar who does not answer leaves its endings unknown.
func (s *Service) Free(ctx context.Context, label string, endings []Sold) []registrar.Free {
	names := make([]Name, len(endings))
	for i, e := range endings {
		names[i] = Name{Label: label, Sold: e}
	}
	return s.FreeNames(ctx, names)
}

// Name is a domain that somebody could order.
type Name struct {
	Label string
	Sold  Sold
}

func (n Name) String() string { return n.Label + "." + n.Sold.Ending.Name }

// FreeNames is Free for names of several labels.
func (s *Service) FreeNames(ctx context.Context, names []Name) []registrar.Free {
	now := s.now()
	out := make([]registrar.Free, len(names))
	ask := map[uuid.UUID][]int{}
	for i, n := range names {
		out[i] = registrar.IsUnknown
		if free, ok := s.found.get(foundKey(n), now); ok {
			out[i] = free
			continue
		}
		ask[n.Sold.Registrar.ID] = append(ask[n.Sold.Registrar.ID], i)
	}
	ctx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, all := range ask {
		for some := range slices.Chunk(all, registrar.MostNames) {
			wg.Go(func() { s.askFree(ctx, names, some, out, now) })
		}
	}
	wg.Wait()
	return out
}

func foundKey(n Name) string { return n.Sold.Registrar.ID.String() + " " + n.String() }

func (s *Service) askFree(ctx context.Context, all []Name, some []int, out []registrar.Free, now time.Time) {
	r := all[some[0]].Sold.Registrar
	c, err := s.registrarOf(r)
	names := make([]string, len(some))
	for i, at := range some {
		names[i] = all[at].String()
	}
	var found []registrar.Found
	if err == nil {
		found, err = c.Check(ctx, names)
	}
	if err != nil {
		// What it says can have the name in it.
		s.log.WarnContext(ctx, "a registrar did not say which names are free", "registrar", r.Kind, "problem", kindOf(err))
		return
	}
	for _, f := range found {
		if i := slices.Index(names, f.Name); i >= 0 {
			out[some[i]] = f.Free
			if f.Free != registrar.IsUnknown {
				s.found.put(foundKey(all[some[i]]), f.Free, now)
			}
		}
	}
}

// kindOf says what kind of error a registrar's is, without its words.
func kindOf(err error) string {
	for _, is := range []error{
		registrar.ErrLater, registrar.ErrKey, registrar.ErrAddress, registrar.ErrMoney, registrar.ErrTaken, registrar.ErrGone, registrar.ErrCode, registrar.ErrStays, registrar.ErrRenewed,
		registrar.ErrEarly, registrar.ErrPremium, registrar.ErrCannot, registrar.ErrRefused, context.DeadlineExceeded, context.Canceled,
	} {
		if errors.Is(err, is) {
			return is.Error()
		}
	}
	return "something else"
}
