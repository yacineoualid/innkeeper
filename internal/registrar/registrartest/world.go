// SPDX-License-Identifier: AGPL-3.0-only

// Package registrartest has a made-up world of domains for tests. The made-up registrars in
// openprovidertest and opensrstest sell what is in it, each in its own language. The scenarios
// here are the same for all, and can be run against the registrars' accounts for trying out.
package registrartest

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
)

// Prices are what an ending costs, in cents of the account's currency.
type Prices struct {
	Register, Renew, Move, Restore, RestoreEarly int64
	// EarlyDays and RestoreDays are for how long a domain can be had back.
	EarlyDays, RestoreDays int
}

// Domain is one in the account.
type Domain struct {
	ID          int
	Name        string
	State       registrar.State
	Waits       registrar.Waiting
	Why         string
	Since, Ends time.Time
	Locked      bool
	Itself      bool
	NameServers []string
	Keys        []registrar.Key
	Code        string
	Holder      registrar.Holder
	// Proven is when the holder confirmed who they are, and Asked when they were asked to.
	Proven, Asked time.Time
	// Arrives is when a domain that moves is here.
	Arrives time.Time
	// Deleted is when it was given back or ran out.
	Deleted time.Time
	// Reminded is how often the holder was written to again.
	Reminded int
	// NoLock says that its registry has none.
	NoLock bool
}

// Elsewhere is a domain that is with another registrar.
type Elsewhere struct {
	Code   string
	Locked bool
	Ends   time.Time
	// NameServers are those that it keeps when it moves here, as with some registries. None means that
	// it gets those of the order.
	NameServers []string
}

// World is all domains that there are, and the host's account with a registrar.
type World struct {
	mu sync.Mutex
	// now is the time in it.
	now time.Time
	// balance is in cents.
	balance int64
	prices  map[string]Prices
	domains map[string]*Domain
	others  map[string]*Elsewhere
	premium map[string]bool
	last    int
	// lose is how many of the next answers get lost, after what they are about has happened.
	lose int
	// down says that nobody answers, and nothing happens.
	down  bool
	keeps bool
	// slow says that registering takes a while.
	slow bool
	// refuses are names of holders and of name servers that no registry takes.
	refuses []string
	// before is how long before the registry's day the registrar ends a domain.
	before time.Duration
	// calls counts what was asked for, by what the registrar calls it.
	calls map[string]int
}

// ProofDays is how long a holder has to confirm who they are.
const ProofDays = 15

// New returns a world with a few endings and 100.00 in the account.
func New(now time.Time) *World {
	return &World{
		now: now.UTC().Truncate(time.Second), balance: 100_00, last: 1000,
		prices: map[string]Prices{
			"com": {Register: 9_77, Renew: 10_52, Move: 9_77, Restore: 80_00, RestoreEarly: 10_52, EarlyDays: 40, RestoreDays: 30},
			"de":  {Register: 4_10, Renew: 4_10, Move: 4_10, Restore: 25_00, RestoreDays: 30},
			"eu":  {Register: 5_00, Renew: 5_00, Move: 5_00, Restore: 30_00, RestoreDays: 40},
			"us":  {Register: 7_00, Renew: 7_00, Move: 7_00, Restore: 60_00, EarlyDays: 30, RestoreDays: 30},
			"es":  {Register: 6_00, Renew: 6_00, Move: 0, Restore: 40_00, RestoreDays: 20},
		},
		domains: map[string]*Domain{}, others: map[string]*Elsewhere{}, premium: map[string]bool{}, calls: map[string]int{},
	}
}

// Now is the time in the world.
func (w *World) Now() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.now }

// Pass lets time go by.
func (w *World) Pass(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = w.now.Add(d)
	w.tick()
}

// Set changes something in the world, or in a domain of the account.
func (w *World) Set(do func(w *World)) { w.mu.Lock(); defer w.mu.Unlock(); do(w) }

// These are for Set.

// SetBalance says how much money is in the account.
func (w *World) SetBalance(cents int64) { w.balance = cents }

// SetPrices says what an ending costs.
func (w *World) SetPrices(ending string, p Prices) { w.prices[ending] = p }

// Lose loses the answers to the next calls that change something.
func (w *World) Lose(n int) { w.lose = n }

// Down says whether anybody answers.
func (w *World) Down(down bool) { w.down = down }

// Slow says whether registering takes a while.
func (w *World) Slow(slow bool) { w.slow = slow }

// Premium says that a name costs more than others.
func (w *World) Premium(name string) { w.premium[name] = true }

// Refuses says which last names of holders, and which name servers, no registry takes.
func (w *World) Refuses(names ...string) { w.refuses = names }

// EndsBefore says how long before the registry's day the registrar ends what is not renewed.
func (w *World) EndsBefore(d time.Duration) { w.before = d }

// Keeps says that no registry takes a domain back.
func (w *World) Keeps(keeps bool) { w.keeps = keeps }

// Parked are the name servers of a domain that ran out.
var Parked = []string{"park1.registrar.example", "park2.registrar.example"}

// Put puts a domain with another registrar.
func (w *World) Put(name string, e Elsewhere) { w.others[name] = &e }

// Have returns a domain of the account to look at and to change, or nil.
func (w *World) Have(name string) *Domain { return w.domains[name] }

// Leave moves a domain of the account to another registrar.
func (w *World) Leave(name string) {
	if d := w.domains[name]; d != nil {
		w.others[name] = &Elsewhere{Code: d.Code, Ends: d.Ends}
		delete(w.domains, name)
	}
}

// Stay has the old registrar say no to a domain that is on its way here. What it cost comes back.
func (w *World) Stay(name, why string) {
	d := w.domains[name]
	d.State, d.Waits, d.Why, d.Arrives = registrar.StateFailed, registrar.WaitsNobody, why, time.Time{}
	_, ending := registrar.Cut(name)
	w.balance += w.prices[ending].Move
}

// Show puts a domain into the account that it did not show before.
func (w *World) Show(d Domain) {
	delete(w.others, d.Name)
	w.domains[d.Name] = &d
}

// Balance is how much money is in the account.
func (w *World) Balance() int64 { w.mu.Lock(); defer w.mu.Unlock(); return w.balance }

// Calls is how often something was asked for.
func (w *World) Calls(what string) int { w.mu.Lock(); defer w.mu.Unlock(); return w.calls[what] }

// calledFor are the names that the registrars have for what is asked of them.
var calledFor = map[string][]string{
	"check": {"POST /v1/domains/check", "LOOKUP"}, "register": {"POST /v1/domains", "SW_REGISTER"}, "look": {"GET /v1/domains", "GET"},
	"remind":  {"POST /v1/customers/verifications/emails/restart", "SEND_REGISTRANT_VERIFICATION_EMAIL"},
	"renew":   {"POST /v1/domains/{id}/renew", "RENEW"},
	"restore": {"POST /v1/domains/{id}/restore", "REDEEM"},
	"move":    {"POST /v1/domains/transfer", "SW_REGISTER"},
}

// Asked is how often either registrar was asked for something: "check", "register", "look",
// "remind", "renew", "restore" or "move". Some take more than one call for it.
func (w *World) Asked(what string) (n int) {
	all := calledFor[what]
	if len(all) == 0 {
		panic("nobody can be asked for " + what)
	}
	for _, c := range all {
		n += w.Calls(c)
	}
	return n
}

// Copy returns a domain of the account as it is now.
func (w *World) Copy(name string) (Domain, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.domains[name]
	if d == nil {
		return Domain{}, false
	}
	return *d, true
}

// tick has happen what happens by itself.
func (w *World) tick() {
	for name, d := range w.domains {
		if d.State == registrar.StateMoving && !d.Arrives.IsZero() && !w.now.Before(d.Arrives) {
			d.State, d.Waits, d.Arrives = registrar.StateActive, registrar.WaitsNobody, time.Time{}
			delete(w.others, name)
		}
		for d.State == registrar.StateActive && !w.now.Before(d.Ends.Add(-w.before)) {
			_, ending := registrar.Cut(name)
			if d.Itself && w.balance >= w.prices[ending].Renew {
				w.balance -= w.prices[ending].Renew
				d.Ends = d.Ends.AddDate(1, 0, 0)
				continue
			}
			d.State, d.Deleted, d.NameServers, d.Keys = registrar.StateEnded, d.Ends.Add(-w.before), Parked, nil
		}
		if d.State == registrar.StateEnded && w.now.After(w.restoreBy(d)) {
			delete(w.domains, name)
		}
	}
}

func (w *World) restoreBy(d *Domain) time.Time {
	_, ending := registrar.Cut(d.Name)
	p := w.prices[ending]
	return d.Deleted.AddDate(0, 0, p.EarlyDays+p.RestoreDays)
}

// Call is one call of a registrar's interface, for the made-up registrars. It holds the world
// while it goes on.
type Call struct{ w *World }

// Begin begins a call. Ok is false if nobody answers.
func (w *World) Begin(what string) (c Call, ok bool) {
	w.mu.Lock()
	w.calls[what]++
	if w.down {
		w.mu.Unlock()
		return Call{}, false
	}
	w.tick()
	return Call{w}, true
}

// End ends it. Changed says that it changed something. If it returns false, the answer is lost.
func (c Call) End(changed bool) bool {
	defer c.w.mu.Unlock()
	if changed && c.w.lose > 0 {
		c.w.lose--
		return false
	}
	return true
}

// Now is the time.
func (c Call) Now() time.Time { return c.w.now }

// Balance is how much money is there.
func (c Call) Balance() int64 { return c.w.balance }

// Prices returns those of an ending.
func (c Call) Prices(ending string) (Prices, bool) { p, ok := c.w.prices[ending]; return p, ok }

// Find returns a domain of the account.
func (c Call) Find(name string) (*Domain, error) {
	if d := c.w.domains[name]; d != nil {
		return d, nil
	}
	return nil, registrar.ErrGone
}

// ByID returns a domain of the account by its number.
func (c Call) ByID(id int) (*Domain, error) {
	for _, d := range c.w.domains {
		if d.ID == id {
			return d, nil
		}
	}
	return nil, registrar.ErrGone
}

// All returns all domains of the account, the oldest first.
func (c Call) All() []*Domain {
	return slices.SortedFunc(maps.Values(c.w.domains), func(a, b *Domain) int { return a.ID - b.ID })
}

// Free says whether a name can be registered.
func (c Call) Free(name string) registrar.Free {
	_, ending := registrar.Cut(name)
	_, sold := c.w.prices[ending]
	switch {
	case !sold:
		return registrar.IsUnknown
	case c.w.domains[name] != nil && c.w.domains[name].State != registrar.StateFailed, c.w.others[name] != nil:
		return registrar.IsTaken
	case c.w.premium[name]:
		return registrar.IsPremium
	}
	return registrar.IsFree
}

func (c Call) pay(cents int64) error {
	if c.w.balance < cents {
		return registrar.ErrMoney
	}
	c.w.balance -= cents
	return nil
}

func (c Call) make(name string, h registrar.Holder, servers []string) *Domain {
	c.w.last++
	d := &Domain{
		ID: c.w.last, Name: name, State: registrar.StateActive, Since: c.w.now, Ends: c.w.now.AddDate(1, 0, 0), NameServers: servers, Holder: h,
		Code: "secret-" + strings.ReplaceAll(name, ".", "-"), Asked: c.w.now,
	}
	c.w.domains[name] = d
	return d
}

// Refused returns the first of some names that no registry takes, or nothing.
func (c Call) Refused(names ...string) string {
	if i := slices.IndexFunc(names, func(n string) bool { return slices.Contains(c.w.refuses, n) }); i >= 0 {
		return names[i]
	}
	return ""
}

// Register registers a domain.
func (c Call) Register(name string, h registrar.Holder, servers []string) (*Domain, error) {
	switch c.Free(name) {
	case registrar.IsTaken:
		return nil, registrar.ErrTaken
	case registrar.IsPremium:
		return nil, registrar.ErrPremium
	case registrar.IsUnknown:
		return nil, registrar.ErrCannot
	}
	if c.Refused(h.LastName) != "" {
		return nil, registrar.ErrRefused
	}
	_, ending := registrar.Cut(name)
	if err := c.pay(c.w.prices[ending].Register); err != nil {
		return nil, err
	}
	d := c.make(name, h, servers)
	if c.w.slow {
		d.State, d.Arrives = registrar.StateMoving, c.w.now.Add(time.Hour)
	}
	return d, nil
}

// Move brings a domain here within five days.
func (c Call) Move(name, code string, h registrar.Holder, servers []string) (*Domain, error) {
	from := c.w.others[name]
	switch {
	case from == nil:
		return nil, registrar.ErrRefused
	case from.Locked:
		return nil, registrar.ErrStays
	case from.Code != code:
		return nil, registrar.ErrCode
	}
	_, ending := registrar.Cut(name)
	if err := c.pay(c.w.prices[ending].Move); err != nil {
		return nil, err
	}
	if from.NameServers != nil {
		servers = from.NameServers
	}
	d := c.make(name, h, servers)
	d.State, d.Waits, d.Arrives = registrar.StateMoving, registrar.WaitsRegistry, c.w.now.AddDate(0, 0, 5)
	d.Ends = from.Ends.AddDate(1, 0, 0)
	return d, nil
}

// Renew renews a domain for a year.
func (c Call) Renew(d *Domain) error {
	if d.State != registrar.StateActive {
		return registrar.ErrRefused
	}
	_, ending := registrar.Cut(d.Name)
	if err := c.pay(c.w.prices[ending].Renew); err != nil {
		return err
	}
	d.Ends = d.Ends.AddDate(1, 0, 0)
	return nil
}

// Early says whether a domain that ran out can be had back for the price of a year.
func (c Call) Early(d *Domain) bool {
	_, ending := registrar.Cut(d.Name)
	return c.w.now.Before(d.Deleted.AddDate(0, 0, c.w.prices[ending].EarlyDays))
}

// Restore gets a domain back, and renews it for a year.
func (c Call) Restore(d *Domain) error {
	if d.State != registrar.StateEnded {
		return registrar.ErrCannot
	}
	_, ending := registrar.Cut(d.Name)
	p := c.w.prices[ending]
	cents := p.Restore
	if c.Early(d) {
		cents = max(p.RestoreEarly, p.Renew)
	}
	if err := c.pay(cents); err != nil {
		return err
	}
	d.State, d.Deleted = registrar.StateActive, time.Time{}
	for !c.w.now.Before(d.Ends.Add(-c.w.before)) {
		d.Ends = d.Ends.AddDate(1, 0, 0)
	}
	return nil
}

// RestoreBy is until when a domain can be had back.
func (c Call) RestoreBy(d *Domain) time.Time { return c.w.restoreBy(d) }

// GiveBack ends a domain. One that is locked stays, as we do not know that of all registries.
func (c Call) GiveBack(d *Domain) error {
	if d.Locked || c.w.keeps {
		return registrar.ErrRefused
	}
	d.State, d.Deleted = registrar.StateEnded, c.w.now
	return nil
}

// Proof says how it is with the holder's proof, and until when they have time.
func (c Call) Proof(d *Domain) (registrar.Proof, time.Time) {
	by := d.Asked.AddDate(0, 0, ProofDays)
	switch {
	case !d.Proven.IsZero():
		return registrar.ProofGiven, time.Time{}
	case c.w.now.Before(by):
		return registrar.ProofOpen, by
	}
	return registrar.ProofLate, by
}
