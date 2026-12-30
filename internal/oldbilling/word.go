// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// WHMCS's own word (ADR-0070, decision 8): Innkeeper asks it for each client what they owe and what credit they
// have, and puts that beside what it read of the database.

const (
	longestURL = 500
	longestKey = 200
	// atOnce is how many clients are asked for at the same time, and batch after how many it is written down. A WHMCS
	// often shares a small server with all else that a host has.
	atOnce = 3
	batch  = 30
	// tries is how often one client is asked for before Innkeeper stops.
	tries = 4
)

// key is what is sealed.
type key struct {
	Identifier string `json:"identifier"`
	Secret     string `json:"secret"`
}

func about(seller uuid.UUID) []byte { return []byte("old-words:" + seller.String()) }

var errAddress = connect.NewError(connect.CodeInvalidArgument, "write the address of WHMCS, such as https://billing.example.com. It has to begin with https://")

// address makes the address of a WHMCS of what somebody wrote, or copied out of their browser.
func address(s string) (string, error) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > longestURL || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errAddress
	}
	path := strings.TrimSuffix(u.Path, "/includes/api.php")
	if i := strings.LastIndex(path, "/"); strings.HasSuffix(path, ".php") {
		path = path[:i] // the page that was open
	}
	return (&url.URL{Scheme: "https", Host: u.Host, Path: strings.TrimRight(path, "/")}).String(), nil
}

// door reads where a WHMCS is, and a key for it, from what somebody wrote.
func door(url, identifier, secret string) (at string, plain []byte, err error) {
	if at, err = address(url); err != nil {
		return "", nil, err
	}
	k := key{Identifier: strings.TrimSpace(identifier), Secret: strings.TrimSpace(secret)}
	if k.Identifier == "" || k.Secret == "" || len(k.Identifier) > longestKey || len(k.Secret) > longestKey {
		return "", nil, form.Invalid("write the identifier and the secret that WHMCS has made")
	}
	plain, err = json.Marshal(k) //nolint:gosec // whoever calls seals it
	return at, plain, err
}

// AskOldBilling implements the OldBillingService.
func (s *Service) AskOldBilling(ctx context.Context, req *oldbillingv1.AskOldBillingRequest) (*oldbillingv1.AskOldBillingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	at, plain, err := door(req.GetUrl(), req.GetIdentifier(), req.GetSecret())
	if err != nil {
		return nil, s.fail(ctx, "ask another billing program", err)
	}
	now := s.now()
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		row, err := q.LockOldBilling(ctx, seller.ID)
		if store.IsNotFound(err) || err == nil && row.Book == nil {
			return errNone
		}
		if err != nil {
			return err
		}
		if row.ReadingSince != nil {
			return errReading
		}
		sealed, err := s.cfg.Keyring.Seal(plain, about(seller.ID))
		if err != nil {
			return err
		}
		if err := q.BeginToAskOldBilling(ctx, db.BeginToAskOldBillingParams{SellerID: seller.ID, Url: at, Inside: req.GetInside(), KeySealed: sealed, AskedBy: &by.User, Now: &now}); err != nil {
			return err
		}
		if err := q.ForgetOldSaid(ctx, seller.ID); err != nil {
			return err
		}
		if err := q.UseOldBilling(ctx, db.UseOldBillingParams{SellerID: seller.ID, Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingAsked, "seller", seller.ID, now, map[string]string{"url": at})
	})
	if err != nil {
		return nil, s.fail(ctx, "ask another billing program", err)
	}
	s.WakeAsking()
	return &oldbillingv1.AskOldBillingResponse{}, nil
}

// StopAskingOldBilling implements the OldBillingService.
func (s *Service) StopAskingOldBilling(ctx context.Context, _ *oldbillingv1.StopAskingOldBillingRequest) (*oldbillingv1.StopAskingOldBillingResponse, error) {
	err := s.tx(ctx, func(q *db.Queries) error {
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		w, err := q.LockOldWords(ctx, seller.ID)
		if store.IsNotFound(err) || err == nil && w.AskingSince == nil {
			return nil
		}
		if err != nil {
			return err
		}
		now := s.now()
		return q.EndOldAsking(ctx, db.EndOldAskingParams{SellerID: seller.ID, Now: &now, Problem: "Somebody stopped it."})
	})
	if err != nil {
		return nil, s.fail(ctx, "stop asking another billing program", err)
	}
	return &oldbillingv1.StopAskingOldBillingResponse{}, nil
}

// WakeAsking has RunAsking look at once.
func (s *Service) WakeAsking() {
	select {
	case s.wakeAsking <- struct{}{}:
	default:
	}
}

// RunAsking asks other billing programs for their clients until ctx ends. It takes its time, so it does not keep Run
// from anything.
func (s *Service) RunAsking(ctx context.Context) {
	for {
		if err := errors.Join(s.AskRound(ctx), s.CardRound(ctx)); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "ask other billing programs", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wakeAsking:
		case <-time.After(lookEvery):
		}
	}
}

// AskRound asks for all who are not asked for yet, one firm after the other.
func (s *Service) AskRound(ctx context.Context) error {
	waiting, err := s.store.Queries().OldBillingsToAsk(ctx)
	if err != nil {
		return err
	}
	for _, id := range waiting {
		if err := s.askAll(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// askAll asks for all clients of a firm.
func (s *Service) askAll(ctx context.Context, seller uuid.UUID) error {
	q := s.store.Queries()
	w, err := q.GetOldWords(ctx, seller)
	if store.IsNotFound(err) || err == nil && w.AskingSince == nil {
		return nil // somebody stopped it meanwhile
	}
	if err != nil {
		return err
	}
	kept, _, _, err := s.kept(ctx, q, seller)
	if err != nil {
		return err
	}
	var k key
	plain, err := s.cfg.Keyring.Open(w.KeySealed, about(seller))
	if err == nil {
		err = json.Unmarshal(plain, &k)
	}
	if err != nil {
		s.log.ErrorContext(ctx, "open the key of another billing program", "seller", seller, "error", err)
		return s.endAsking(ctx, w, "Its key cannot be read any more. Enter it again.")
	}
	had, err := q.ListOldSaid(ctx, seller)
	if err != nil {
		return err
	}
	client, done := s.caller(w.Inside)
	defer done()
	door := whmcs.Door{URL: w.Url, Identifier: k.Identifier, Secret: k.Secret, HTTP: client}
	// The first one alone: with a wrong key, WHMCS should not take this for a break-in.
	rest := waiting(kept, had)
	first := min(len(rest), 1)
	for _, some := range slices.Concat(slices.Collect(slices.Chunk(rest[:first], 1)), slices.Collect(slices.Chunk(rest[first:], batch))) {
		said, why := askSome(ctx, s.cfg.Pause, some, door.Ask)
		if ctx.Err() != nil {
			return ctx.Err() // it goes on when the control plane starts again
		}
		if goes, err := s.writeDown(ctx, w, said); err != nil || !goes {
			return err
		}
		if why != nil {
			return s.endAsking(ctx, w, trouble(why))
		}
	}
	return s.endAsking(ctx, w, "")
}

// sums are what was read of each client who owes or has anything.
func (k *Kept) sums() map[int64]whmcs.Sum {
	out := map[int64]whmcs.Sum{}
	for _, x := range k.Book.Sums(k.Findings) {
		out[x.Client] = x
	}
	return out
}

// waiting are the clients who are not asked for yet: first those who have or owe something.
func waiting(kept *Kept, had []db.ListOldSaidRow) []int64 {
	known := map[int64]bool{}
	for _, x := range had {
		known[x.Client] = true
	}
	matters := map[int64]bool{}
	for id, sum := range kept.sums() {
		matters[id] = sum.Owed != 0 || sum.Credit != 0 || sum.Year != 0
	}
	var out []int64
	for id := range kept.Book.Clients {
		if !known[id] {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b int64) int {
		if matters[a] != matters[b] {
			if matters[a] {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	return out
}

// askSome asks for a few clients. What was said comes back also if something goes wrong with one of them.
func askSome[T any](ctx context.Context, pause time.Duration, clients []int64, ask func(context.Context, int64) (T, error)) (map[int64]T, error) {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		said = map[int64]T{}
		why  error
		next = make(chan int64)
	)
	for range atOnce {
		wg.Go(func() {
			for id := range next {
				x, err := askOne(ctx, pause, id, ask)
				mu.Lock()
				if err == nil {
					said[id] = x
				} else if why == nil {
					why = err
				}
				mu.Unlock()
			}
		})
	}
	for _, id := range clients {
		mu.Lock()
		stop := why != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		next <- id
	}
	close(next)
	wg.Wait()
	return said, why
}

// askOne asks for one client, and again after a while if there is no answer.
func askOne[T any](ctx context.Context, pause time.Duration, client int64, ask func(context.Context, int64) (T, error)) (T, error) {
	for try := 1; ; try++ {
		said, err := ask(ctx, client)
		var no whmcs.RefusedError
		var ours *connect.Error
		if err == nil || errors.As(err, &no) || errors.As(err, &ours) || errors.Is(err, inside.ErrHere) || errors.Is(err, inside.ErrInside) || errors.Is(err, inside.ErrNever) || try == tries {
			return said, err
		}
		select {
		case <-ctx.Done():
			return said, ctx.Err()
		case <-time.After(pause << (2 * (try - 1))):
		}
	}
}

// trouble says why it stopped, for people.
func trouble(err error) string {
	var no whmcs.RefusedError
	var in *url.Error
	var ours *connect.Error
	switch {
	case errors.As(err, &ours):
		return sentence(ours.Message())
	case errors.As(err, &no):
		return strings.ToUpper(no.Why[:1]) + no.Why[1:] + "."
	case errors.Is(err, inside.ErrHere):
		return "Nothing was asked: " + inside.ErrHere.Error() + "."
	case errors.Is(err, inside.ErrInside):
		return "Nothing was asked: " + inside.ErrInside.Error() + "."
	case errors.Is(err, inside.ErrNever):
		return "Nothing was asked: " + inside.ErrNever.Error() + "."
	case errors.As(err, &in):
		err = in.Err // without the whole address
	}
	return "It does not answer: " + strings.TrimSuffix(err.Error(), ".") + "."
}

// writeDown keeps what was said, and reports whether it goes on: not if somebody stopped it, or begun anew.
func (s *Service) writeDown(ctx context.Context, w db.OldWord, said map[int64]whmcs.Said) (goes bool, err error) {
	p := db.AddOldSaidParams{SellerID: w.SellerID}
	for id, x := range said {
		p.Clients, p.Owed, p.Credit, p.Whole, p.Gone = append(p.Clients, id), append(p.Owed, int64(x.Owed)), append(p.Credit, int64(x.Credit)), append(p.Whole, x.Whole), append(p.Gone, x.Gone)
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if goes, err = same(ctx, q, w); err != nil || !goes || len(said) == 0 {
			return err
		}
		return q.AddOldSaid(ctx, p)
	})
	return goes, err
}

// same reports whether it is still this round that asks.
func same(ctx context.Context, q *db.Queries, w db.OldWord) (bool, error) {
	now, err := q.LockOldWords(ctx, w.SellerID)
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil && now.AskingSince != nil && now.AskingSince.Equal(*w.AskingSince), err
}

func (s *Service) endAsking(ctx context.Context, w db.OldWord, problem string) error {
	return s.tx(ctx, func(q *db.Queries) error {
		goes, err := same(ctx, q, w)
		if err != nil || !goes {
			return err
		}
		now := s.now()
		return q.EndOldAsking(ctx, db.EndOldAskingParams{SellerID: w.SellerID, Now: &now, Problem: problem})
	})
}

// caller returns what asks. The staff choose the address, and the control plane stands where outsiders do not: so it
// looks at each address when it connects, and goes nowhere that an answer sends it (as for webhooks, ADR-0057).
func (s *Service) caller(private bool) (*http.Client, func()) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return inside.ErrNever
		}
		return s.cfg.Reach(to, private)
	}}
	// No proxy: it would connect somewhere without being looked at.
	t := &http.Transport{DialContext: dialer.DialContext, TLSClientConfig: s.cfg.Trust.Clone(), TLSHandshakeTimeout: 10 * time.Second, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: atOnce, MaxResponseHeaderBytes: 64 << 10}
	return &http.Client{
		Transport: t, Timeout: 40 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, t.CloseIdleConnections
}

// own is what WHMCS said itself, beside what was read.
type own struct {
	words db.OldWord
	said  []db.ListOldSaidRow
	odd   []whmcs.Odd
	gone  int
}

func readOwn(ctx context.Context, q *db.Queries, seller uuid.UUID, k *Kept) (*own, error) {
	w, err := q.GetOldWords(ctx, seller)
	if store.IsNotFound(err) {
		return nil, nil //nolint:nilnil // nobody has asked
	}
	if err != nil {
		return nil, err
	}
	o := &own{words: w}
	if o.said, err = q.ListOldSaid(ctx, seller); err != nil {
		return nil, err
	}
	sums := k.sums()
	slices.SortFunc(o.said, func(a, b db.ListOldSaidRow) int { return cmp.Compare(a.Client, b.Client) })
	for _, x := range o.said {
		is, sum := whmcs.Said{Owed: whmcs.Amount(x.Owed), Credit: whmcs.Amount(x.Credit), Whole: x.Whole, Gone: x.Gone}, sums[x.Client]
		switch {
		case is.Gone:
			o.gone++
		case is.Agrees(sum.Owed, sum.Credit):
		default:
			if !(whmcs.Said{Owed: is.Owed, Whole: is.Whole}).Agrees(sum.Owed, 0) {
				o.odd = append(o.odd, whmcs.Odd{Client: x.Client, What: "what they owe, as WHMCS says it", Is: is.Owed, Should: sum.Owed})
			}
			if is.Credit != sum.Credit {
				o.odd = append(o.odd, whmcs.Odd{Client: x.Client, What: "their credit, as WHMCS says it", Is: is.Credit, Should: sum.Credit})
			}
		}
	}
	return o, nil
}

func (o *own) message(k *Kept) *oldbillingv1.OldWords {
	if o == nil {
		return nil
	}
	wrong := map[int64]bool{}
	for _, x := range o.odd {
		wrong[x.Client] = true
	}
	all := len(o.said) - o.gone
	out := &oldbillingv1.OldWords{Url: o.words.Url, Inside: o.words.Inside, Asking: o.words.AskingSince != nil, Problem: o.words.Problem, Clients: count(len(k.Book.Clients)), Asked: count(len(o.said)), Gone: count(o.gone), Same: &oldbillingv1.OldTest{Good: count(all - len(wrong)), All: count(all)}}
	if o.words.AskedAt != nil {
		out.AskedAt = timestamppb.New(*o.words.AskedAt)
	}
	return out
}

// from are the addresses from which this server asks, as WHMCS lets in only those that it is told.
func from(ctx context.Context, q *db.Queries) ([]string, error) {
	four, six, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc([]string{four, six}, func(s string) bool { return s == "" }), nil
}
