// SPDX-License-Identifier: AGPL-3.0-only

package registrartest

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
)

// Traits are in what registrars differ, and what is right all the same.
type Traits struct {
	// Currency is that of the account.
	Currency string
	// Offset is how long before the registry's own day a domain has to be renewed.
	Offset time.Duration
	// SeesEnded says that a domain that ran out can still be looked at. Otherwise it is there as if
	// nothing had happened in its first days, but for its end, and gone after that.
	SeesEnded bool
	// Restores says that prices and days for getting a domain back are known.
	Restores bool
	// Register, Renew, SetNameServers and Look are what the registrar calls these.
	Register, Renew, SetNameServers, LookUp string
	// PerPage is how many domains are listed at once.
	PerPage int
}

// Ada is a holder in Germany.
var Ada = registrar.Holder{
	FirstName: "Ada", LastName: "Müller & Söhne", Firm: "Müller <Web> GmbH", Street: "Blumenweg 3", Postcode: "10115", City: "Berlin", Country: "DE", Email: "ada@example.org", Phone: "+49 30 1234567", Language: "de",
}

// Servers answer for the domains in the scenarios.
var Servers = []string{"ns1.ada.example", "ns2.ada.example"}

// Key is one as Innkeeper makes them.
var Key = registrar.Key{
	Flags: 257, Protocol: 3, Algorithm: 13, PublicKey: "oJMRESz5E4gYzS/q6XDrvU1qMPYIjCWzJaOau8XNEZeqCYKD5ar0IRd8KqXXFJkqmVfRvMGPmM1x8fGAa2XhSA==",
	Tag: 55648, Digest: "B4C8C1FE2E7477127B27115656AD6256F424625BF5C1E2770CE6D6E37DF61D17",
}

func want(t *testing.T, err, is error) {
	t.Helper()
	if !errors.Is(err, is) {
		t.Fatalf("the error is %v, and not %v", err, is)
	}
}

func fine(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Scenarios are what each registrar has to do in the same way. Begin returns one with a world
// of its own.
func Scenarios(t *testing.T, traits Traits, begin func(t *testing.T) (registrar.Registrar, *World)) {
	order := func(name string) registrar.Order {
		return registrar.Order{Name: name, Holder: Ada, NameServers: Servers}
	}
	look := func(t *testing.T, r registrar.Registrar, name string) registrar.Domain {
		t.Helper()
		d, err := r.Look(t.Context(), name)
		fine(t, err)
		return d
	}
	ends := func(w *World, name string) time.Time {
		d, _ := w.Copy(name)
		return d.Ends.Add(-traits.Offset)
	}

	t.Run("Account", func(t *testing.T) {
		r, w := begin(t)
		a, err := r.Account(t.Context())
		fine(t, err)
		if a.ID == "" || a.Balance.Units() != w.Balance() || a.Balance.Currency() != traits.Currency {
			t.Errorf("the account is %+v", a)
		}
	})

	t.Run("Check", func(t *testing.T) {
		r, w := begin(t)
		w.Set(func(w *World) { w.Premium("gold.com"); w.Put("taken.com", Elsewhere{Code: "x"}) })
		names := []string{"free.com", "taken.com", "gold.com", "free.de", "what.nowhere", "xn--bcher-kva.de"}
		found, err := r.Check(t.Context(), names)
		fine(t, err)
		var got []string
		for i, f := range found {
			if f.Name != names[i] {
				t.Fatalf("the answers are in another order: %v", found)
			}
			got = append(got, string(f.Free))
		}
		if s := strings.Join(got, " "); s != "free taken premium free unknown free" {
			t.Error(s)
		}
		if found, err := r.Check(t.Context(), nil); err != nil || len(found) != 0 {
			t.Errorf("no names: %v, %v", found, err)
		}
	})

	t.Run("Endings", func(t *testing.T) {
		r, _ := begin(t)
		names := []string{"us", "com", "nowhere", "es"}
		all, err := r.Endings(t.Context(), names)
		fine(t, err)
		if len(all) != len(names) {
			t.Fatal(all)
		}
		for i, e := range all {
			if e.Name != names[i] || (e.Cannot == "") != (i < 2) {
				t.Errorf("%+v", e)
			}
		}
		com := all[1]
		if com.Register.String() != "9.77 "+traits.Currency || com.Renew.String() != "10.52 "+traits.Currency || com.Move.String() != "9.77 "+traits.Currency || !com.MovesByCode || len(com.Asks) != 0 {
			t.Errorf(".com: %+v", com)
		}
		if traits.Restores {
			if com.Restore.String() != "80.00 "+traits.Currency || com.RestoreEarly.String() != "10.52 "+traits.Currency || com.EarlyDays != 40 || com.RestoreDays != 30 {
				t.Errorf(".com: %+v", com)
			}
		} else if com.Restore != nil || com.RestoreEarly != nil || com.EarlyDays != 0 || com.RestoreDays != 0 {
			t.Errorf("made up: %+v", com)
		}
		if !slices.Equal(all[0].Asks, []registrar.Question{registrar.AsksUSNexus, registrar.AsksUSPurpose}) {
			t.Errorf(".us asks %v", all[0].Asks)
		}
	})

	t.Run("Register", func(t *testing.T) {
		r, w := begin(t)
		w.Set(func(w *World) { w.Premium("gold.com"); w.Put("taken.com", Elsewhere{Code: "x"}) })
		d, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		if d.State != registrar.StateActive || d.Name != "example.com" {
			t.Errorf("%+v", d)
		}
		if w.Balance() != 100_00-9_77 {
			t.Errorf("there are %d left", w.Balance())
		}
		d = look(t, r, "example.com")
		if d.State != registrar.StateActive || !d.Ends.Equal(ends(w, "example.com")) || d.RenewsItself || !slices.Equal(d.NameServers, Servers) || d.HolderEmail != Ada.Email || !d.Lockable {
			t.Errorf("%+v", d)
		}
		have, _ := w.Copy("example.com")
		h := have.Holder
		h.Phone, h.Answers, h.Language = registrarPhone(h.Phone), nil, Ada.Language
		if fmt.Sprint(h) != fmt.Sprint(withDigits(Ada)) {
			t.Errorf("the holder is %+v", h)
		}
		if have.Itself {
			t.Error("the registrar renews it by itself")
		}

		_, err = r.Register(t.Context(), order("example.com"))
		want(t, err, registrar.ErrTaken)
		_, err = r.Register(t.Context(), order("taken.com"))
		want(t, err, registrar.ErrTaken)
		w.Set(func(w *World) { w.SetBalance(9_76) })
		_, err = r.Register(t.Context(), order("other.com"))
		want(t, err, registrar.ErrMoney)
		_, err = r.Look(t.Context(), "other.com")
		want(t, err, registrar.ErrGone)
		if w.Balance() != 9_76 {
			t.Error("somebody paid for nothing")
		}
	})

	t.Run("Questions", func(t *testing.T) {
		r, w := begin(t)
		o := order("example.us")
		_, err := r.Register(t.Context(), o)
		want(t, err, registrar.ErrRefused)
		want(t, r.Fits(o.Holder, "us"), registrar.ErrRefused)
		if w.Calls(traits.Register) != 0 {
			t.Error("the registrar was asked for nothing")
		}
		o.Holder.Answers = map[registrar.Question]string{registrar.AsksUSNexus: "C21", registrar.AsksUSPurpose: "P1"}
		fine(t, r.Fits(o.Holder, "us"))
		_, err = r.Register(t.Context(), o)
		fine(t, err)
		if d, _ := w.Copy("example.us"); d.Holder.Answers[registrar.AsksUSNexus] != "C21" || d.Holder.Answers[registrar.AsksUSPurpose] != "P1" {
			t.Errorf("%+v", d.Holder)
		}
		fine(t, r.Fits(Ada, "eu"))
		_, err = r.Register(t.Context(), order("example.eu"))
		fine(t, err)
		away := Ada
		away.Country = "US"
		want(t, r.Fits(away, "eu"), registrar.ErrRefused)
	})

	t.Run("LostAnswer", func(t *testing.T) {
		r, w := begin(t)
		w.Set(func(w *World) { w.Lose(99) })
		_, err := r.Register(t.Context(), order("example.com"))
		want(t, err, registrar.ErrLater)
		w.Set(func(w *World) { w.Lose(0) })
		// Openprovider has to know the holder first, so what was lost may have been that.
		if _, err := r.Look(t.Context(), "example.com"); errors.Is(err, registrar.ErrGone) {
			w.Set(func(w *World) { w.Lose(0) })
			_, err = r.Register(t.Context(), order("example.com"))
			fine(t, err)
		} else {
			fine(t, err)
		}
		if n := w.Calls(traits.Register); n != 1 {
			t.Errorf("it was registered %d times", n)
		}
		if w.Balance() != 100_00-9_77 {
			t.Errorf("there are %d left", w.Balance())
		}
	})

	t.Run("Slow", func(t *testing.T) {
		r, w := begin(t)
		w.Set(func(w *World) { w.Slow(true) })
		d, err := r.Register(t.Context(), order("example.de"))
		if errors.Is(err, registrar.ErrCannot) {
			t.Skip("not sold here")
		}
		fine(t, err)
		if d.State != registrar.StateMoving {
			t.Errorf("%+v", d)
		}
		w.Pass(2 * time.Hour)
		if d := look(t, r, "example.de"); d.State != registrar.StateActive {
			t.Errorf("%+v", d)
		}
	})

	t.Run("Renew", func(t *testing.T) {
		r, w := begin(t)
		_, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		w.Pass(340 * 24 * time.Hour)
		before := look(t, r, "example.com").Ends
		fine(t, r.Renew(t.Context(), "example.com", before))
		if d := look(t, r, "example.com"); !d.Ends.Equal(before.AddDate(1, 0, 0)) {
			t.Errorf("it ends on %v", d.Ends)
		}
		// Whoever asks again with what they knew before does not pay again.
		want(t, r.Renew(t.Context(), "example.com", before), registrar.ErrRenewed)
		if w.Balance() != 100_00-9_77-10_52 {
			t.Errorf("there are %d left", w.Balance())
		}

		w.Pass(365 * 24 * time.Hour)
		before = look(t, r, "example.com").Ends
		w.Set(func(w *World) { w.Lose(1) })
		want(t, r.Renew(t.Context(), "example.com", before), registrar.ErrLater)
		if n := w.Calls(traits.Renew); n > 3 {
			t.Errorf("it was asked %d times", n)
		}
		if d := look(t, r, "example.com"); !d.Ends.After(before) {
			t.Error("it is not renewed")
		}
		want(t, r.Renew(t.Context(), "example.com", before), registrar.ErrRenewed)
		if w.Balance() != 100_00-9_77-2*10_52 {
			t.Errorf("there are %d left", w.Balance())
		}
		w.Pass(330 * 24 * time.Hour)
		w.Set(func(w *World) { w.SetBalance(1) })
		want(t, r.Renew(t.Context(), "example.com", look(t, r, "example.com").Ends), registrar.ErrMoney)
		want(t, r.Renew(t.Context(), "nobody.com", before), registrar.ErrGone)
	})

	t.Run("RunsOut", func(t *testing.T) {
		r, w := begin(t)
		_, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		w.Pass(367 * 24 * time.Hour)
		d, err := r.Look(t.Context(), "example.com")
		fine(t, err)
		if d.Ends.After(w.Now()) || (d.State == registrar.StateEnded) != traits.SeesEnded || traits.SeesEnded && d.RestoreBy.Before(w.Now()) {
			t.Errorf("%+v", d)
		}
		before := w.Balance()
		fine(t, r.Restore(t.Context(), "example.com", true))
		if d := look(t, r, "example.com"); d.State != registrar.StateActive || !d.Ends.After(w.Now()) || slices.Equal(d.NameServers, Servers) {
			t.Errorf("%+v", d)
		}
		if cost := before - w.Balance(); cost != 10_52 {
			t.Errorf("in its first days, that costs %d", cost)
		}
		w.Pass((365 + 45) * 24 * time.Hour)
		d, err = r.Look(t.Context(), "example.com")
		if traits.SeesEnded {
			fine(t, err)
			if d.State != registrar.StateEnded {
				t.Errorf("%+v", d)
			}
		} else {
			want(t, err, registrar.ErrGone)
			want(t, r.Restore(t.Context(), "example.com", true), registrar.ErrGone)
		}
		w.Set(func(w *World) { w.SetBalance(100_00) })
		fine(t, r.Restore(t.Context(), "example.com", false))
		if d := look(t, r, "example.com"); d.State != registrar.StateActive || !d.Ends.After(w.Now()) || w.Balance() != 20_00 {
			t.Errorf("%+v, and there are %d left", d, w.Balance())
		}
		if err := r.SetLock(t.Context(), "example.com", false); err != nil && !errors.Is(err, registrar.ErrCannot) {
			t.Fatal(err)
		}
		w.Set(func(w *World) { w.Keeps(true) })
		if err := r.GiveBack(t.Context(), "example.com"); !errors.Is(err, registrar.ErrRefused) {
			t.Errorf("a registry that does not take it: %v", err)
		}
		w.Set(func(w *World) { w.Keeps(false) })
		fine(t, r.GiveBack(t.Context(), "example.com"))
		if d, _ := w.Copy("example.com"); d.State != registrar.StateEnded {
			t.Errorf("%+v", d)
		}
	})

	t.Run("Move", func(t *testing.T) {
		r, w := begin(t)
		until := w.Now().AddDate(0, 3, 0)
		w.Set(func(w *World) {
			w.Put("example.com", Elsewhere{Code: "s&cret<1>", Ends: until})
			w.Put("locked.com", Elsewhere{Code: "x", Locked: true, Ends: until})
		})
		o := order("example.com")
		o.Code = "wrong"
		_, err := r.Move(t.Context(), o)
		want(t, err, registrar.ErrCode)
		l := order("locked.com")
		l.Code = "x"
		_, err = r.Move(t.Context(), l)
		want(t, err, registrar.ErrStays)
		if w.Balance() != 100_00 {
			t.Error("somebody paid for nothing")
		}
		o.Code = "s&cret<1>"
		d, err := r.Move(t.Context(), o)
		fine(t, err)
		if d.State != registrar.StateMoving || d.Waits != registrar.WaitsRegistry {
			t.Errorf("%+v", d)
		}
		if d := look(t, r, "example.com"); d.State != registrar.StateMoving {
			t.Errorf("%+v", d)
		}
		w.Pass(6 * 24 * time.Hour)
		if d := look(t, r, "example.com"); d.State != registrar.StateActive || !d.Ends.Equal(until.AddDate(1, 0, 0).Add(-traits.Offset)) || !slices.Equal(d.NameServers, Servers) {
			t.Errorf("%+v", d)
		}
		w.Set(func(w *World) { w.Leave("example.com") })
		_, err = r.Look(t.Context(), "example.com")
		want(t, err, registrar.ErrGone)
	})

	t.Run("Change", func(t *testing.T) {
		r, w := begin(t)
		_, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		others := []string{"a.example.net", "b.example.net", "c.example.net"}
		fine(t, r.SetNameServers(t.Context(), "example.com", others))
		if d := look(t, r, "example.com"); !slices.Equal(d.NameServers, others) {
			t.Errorf("%+v", d)
		}
		fine(t, r.SetKeys(t.Context(), "example.com", []registrar.Key{Key}))
		d, _ := w.Copy("example.com")
		if len(d.Keys) != 1 || d.Keys[0].Algorithm != 13 || d.Keys[0].PublicKey != Key.PublicKey && !strings.EqualFold(d.Keys[0].Digest, Key.Digest) {
			t.Errorf("%+v", d.Keys)
		}
		fine(t, r.SetKeys(t.Context(), "example.com", nil))
		if d, _ := w.Copy("example.com"); len(d.Keys) != 0 {
			t.Errorf("%+v", d.Keys)
		}
		for _, locked := range []bool{true, false, true} {
			fine(t, r.SetLock(t.Context(), "example.com", locked))
			if d := look(t, r, "example.com"); d.Locked != locked {
				t.Errorf("%+v", d)
			}
		}
		fine(t, r.SetLock(t.Context(), "example.com", false))
		code, err := r.Code(t.Context(), "example.com")
		if d, _ := w.Copy("example.com"); err != nil || code == "" || code != d.Code {
			t.Errorf("the code is %q, %v", code, err)
		}
		h := Ada
		h.LastName, h.Firm, h.Email = "Lovelace", "", "lovelace@example.org"
		fine(t, r.SetHolder(t.Context(), "example.com", h))
		if d, _ := w.Copy("example.com"); d.Holder.LastName != "Lovelace" || d.Holder.Firm != "" || d.Holder.Email != h.Email {
			t.Errorf("%+v", d.Holder)
		}
		got, err := r.HolderOf(t.Context(), "example.com")
		fine(t, err)
		// Not every registrar says in which language it writes to somebody.
		got.Language, h.Language, got.Answers = "", "", nil
		if a, b := withDigits(got), withDigits(h); !reflect.DeepEqual(a, b) {
			t.Errorf("it is %+v's, and not %+v's", a, b)
		}
		if d := look(t, r, "example.com"); d.Since.Unix() != w.Now().Unix() {
			t.Errorf("it is registered since %v, and not since %v", d.Since, w.Now())
		}
		_, err = r.HolderOf(t.Context(), "nobody.com")
		want(t, err, registrar.ErrGone)
		// One that is older than Innkeeper, with what nobody could enter there today.
		w.Set(func(w *World) {
			w.Show(Domain{ID: 77, Name: "old.com", State: registrar.StateActive, Since: w.now.AddDate(-9, 0, 0), Ends: w.now.AddDate(0, 3, 0), NameServers: others, Holder: registrar.Holder{LastName: "Old", City: "York", Country: "GB", Phone: "+44"}})
		})
		if got, err = r.HolderOf(t.Context(), "old.com"); err != nil || got.LastName != "Old" || got.Firm != "" || got.Street != "" || got.Phone != "" || got.Country != "GB" {
			t.Errorf("an old one is %+v's, %v", got, err)
		}
		for what, err := range map[string]error{
			"servers": r.SetNameServers(t.Context(), "nobody.com", others), "keys": r.SetKeys(t.Context(), "nobody.com", nil), "lock": r.SetLock(t.Context(), "nobody.com", true),
			"holder": r.SetHolder(t.Context(), "nobody.com", h), "give back": r.GiveBack(t.Context(), "nobody.com"),
		} {
			if !errors.Is(err, registrar.ErrGone) {
				t.Errorf("%s: %v", what, err)
			}
		}
	})

	t.Run("Proof", func(t *testing.T) {
		r, w := begin(t)
		_, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		d := look(t, r, "example.com")
		if d.Proof != registrar.ProofOpen || !d.ProofBy.Equal(w.Now().AddDate(0, 0, ProofDays)) {
			t.Errorf("%+v", d)
		}
		w.Pass(16 * 24 * time.Hour)
		if d := look(t, r, "example.com"); d.Proof != registrar.ProofLate {
			t.Errorf("%+v", d)
		}
		fine(t, r.Remind(t.Context(), d))
		if d, _ := w.Copy("example.com"); d.Reminded != 1 {
			t.Error("nobody was written to")
		}
		w.Set(func(w *World) { w.Have("example.com").Proven = w.now })
		if d := look(t, r, "example.com"); d.Proof != registrar.ProofGiven || !d.ProofBy.IsZero() {
			t.Errorf("%+v", d)
		}
	})

	t.Run("List", func(t *testing.T) {
		r, w := begin(t)
		n := traits.PerPage + 7
		w.Set(func(w *World) {
			for i := range n {
				(Call{w}).make(fmt.Sprintf("number-%d.com", i), Ada, Servers)
			}
		})
		seen := map[string]bool{}
		for page := 0; ; page++ {
			all, more, err := r.List(t.Context(), page)
			fine(t, err)
			for _, d := range all {
				if seen[d.Name] || d.State != registrar.StateActive || !d.Ends.Equal(ends(w, d.Name)) {
					t.Fatalf("%+v", d)
				}
				seen[d.Name] = true
			}
			if !more {
				break
			}
			if page > 3 {
				t.Fatal("it has no end")
			}
		}
		if len(seen) != n {
			t.Errorf("there are %d and not %d", len(seen), n)
		}
	})

	t.Run("Down", func(t *testing.T) {
		r, w := begin(t)
		_, err := r.Register(t.Context(), order("example.com"))
		fine(t, err)
		w.Set(func(w *World) { w.Down(true) })
		_, err = r.Look(t.Context(), "example.com")
		want(t, err, registrar.ErrLater)
		// Go asks once more by itself if a connection breaks that was kept, for what only looks.
		if n := w.Calls(traits.LookUp); n != 3 && n != 4 {
			t.Errorf("it was looked up %d times", n)
		}
		want(t, r.SetNameServers(t.Context(), "example.com", Servers), registrar.ErrLater)
		_, err = r.Account(t.Context())
		want(t, err, registrar.ErrLater)
	})
}

// registrarPhone is a telephone number without what stands between its digits.
func registrarPhone(s string) string {
	return strings.NewReplacer(" ", "", ".", "").Replace(s)
}

func withDigits(h registrar.Holder) registrar.Holder {
	h.Phone = registrarPhone(h.Phone)
	return h
}
