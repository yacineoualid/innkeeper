// SPDX-License-Identifier: AGPL-3.0-only

package openprovider

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar"
)

const (
	// perPage is how many domains are listed at once.
	perPage = 500
	// ecdsa is the number of the kind of keys that Innkeeper makes: ECDSA with P-256.
	ecdsa = 13
)

// price is one as Openprovider writes it. Its number is kept as it stands there: read as a
// number with a fraction, some cents would not be what they were.
type price struct {
	Price    json.Number `json:"price"`
	Currency string      `json:"currency"`
}

// prices has one in the currency of what is sold, and one in that of the account.
type prices struct {
	Product  price `json:"product"`
	Reseller price `json:"reseller"`
}

// amount reads a price. Nil if there is none.
func (p *prices) amount() (*money.Amount, error) {
	if p == nil {
		return nil, nil
	}
	one := p.Reseller
	if one.Currency == "" {
		one = p.Product
	}
	if one.Currency == "" || one.Price == "" {
		return nil, nil
	}
	a, err := money.Parse(one.Price.String(), one.Currency)
	if err != nil {
		return nil, fmt.Errorf("%w: a price: %w", registrar.ErrLater, err)
	}
	return &a, nil
}

// domainName is a name as Openprovider wants it.
type domainName struct {
	Name      string `json:"name"`
	Extension string `json:"extension"`
}

func split(name string) domainName {
	label, ending := registrar.Cut(name)
	return domainName{Name: label, Extension: ending}
}

func (n domainName) String() string { return n.Name + "." + n.Extension }

// Account implements registrar.Registrar.
func (c *Client) Account(ctx context.Context) (registrar.Account, error) {
	var out struct {
		ID       json.Number `json:"id"`
		Company  string      `json:"company_name"`
		Balance  json.Number `json:"balance"`
		Settings struct {
			Currency string `json:"currency"`
		} `json:"settings"`
	}
	if err := c.look(ctx, "/resellers", url.Values{"with_settings": {"true"}}, &out); err != nil {
		return registrar.Account{}, err
	}
	balance, err := money.Parse(cmp.Or(out.Balance.String(), "0"), cmp.Or(out.Settings.Currency, "EUR"))
	if err != nil {
		return registrar.Account{}, fmt.Errorf("%w: the balance: %w", registrar.ErrLater, err)
	}
	return registrar.Account{ID: out.ID.String(), Name: out.Company, Balance: balance}, nil
}

// Check implements registrar.Registrar.
func (c *Client) Check(ctx context.Context, names []string) ([]registrar.Found, error) {
	if len(names) == 0 {
		return nil, nil
	}
	in := struct {
		Domains []domainName `json:"domains"`
	}{}
	for _, n := range names {
		in.Domains = append(in.Domains, split(n))
	}
	var out struct {
		Results []struct {
			Domain  string `json:"domain"`
			Status  string `json:"status"`
			Premium bool   `json:"is_premium"`
		} `json:"results"`
	}
	// It changes nothing, although it is sent like something that does.
	if err := c.do(ctx, http.MethodPost, "/domains/check", nil, in, &out); err != nil {
		return nil, err
	}
	found := make([]registrar.Found, len(names))
	for i, n := range names {
		found[i] = registrar.Found{Name: n, Free: registrar.IsUnknown}
		for _, r := range out.Results {
			switch {
			case !strings.EqualFold(r.Domain, n):
			case r.Status == "free" && r.Premium:
				found[i].Free = registrar.IsPremium
			case r.Status == "free":
				found[i].Free = registrar.IsFree
			case r.Status == "active":
				found[i].Free = registrar.IsTaken
			}
		}
	}
	return found, nil
}

// wanted is something that an ending asks for besides a holder.
type wanted struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// known are the names of what Innkeeper asks for, or need not say.
var known = map[string][]registrar.Question{
	"nexus_category": {registrar.AsksUSNexus}, "applicant_purpose": {registrar.AsksUSPurpose},
	"country_of_citizenship": {registrar.AsksEUCitizenship},
	// Only for names that are not in ASCII, for an address that is shown in place of another, and
	// to show more of private people than has to be.
	"idn_script": nil, "whois_email": nil, "consent_for_publishing": nil,
}

// asks says what an ending asks for, and why it cannot be sold if Innkeeper does not know how.
func (c *Client) asks(ctx context.Context, ending string) (all []registrar.Question, cannot string, err error) {
	for _, path := range []string{"/domains/additional-data", "/domains/additional-data/customers"} {
		var out []wanted
		if err := c.look(ctx, path, url.Values{"domain.extension": {ending}}, &out); err != nil {
			return nil, "", err
		}
		for _, w := range out {
			q, ok := known[w.Name]
			// Some are needed of firms alone, or of people. Then only the words say so.
			if !ok && (w.Required || strings.Contains(strings.ToLower(w.Description), "required")) {
				return nil, "This ending asks for more than Innkeeper knows how to ask: " + words(w.Description) + ".", nil
			}
			for _, one := range q {
				if !slices.Contains(all, one) {
					all = append(all, one)
				}
			}
		}
	}
	slices.Sort(all)
	return all, "", nil
}

// Endings implements registrar.Registrar.
func (c *Client) Endings(ctx context.Context, names []string) ([]registrar.Ending, error) {
	if len(names) == 0 {
		return nil, nil
	}
	var out struct {
		Results []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Min        int    `json:"min_period"`
			Renews     bool   `json:"renew_available"`
			Code       bool   `json:"is_transfer_auth_code_required"`
			Signs      bool   `json:"dnssec_allowed"`
			Kinds      []int  `json:"dnssec_algorithms"`
			EarlyDays  int    `json:"soft_quarantine_period"`
			BackInDays int    `json:"quarantine_period"`
			Prices     struct {
				Create       *prices `json:"create_price"`
				Renew        *prices `json:"renew_price"`
				Transfer     *prices `json:"transfer_price"`
				Restore      *prices `json:"restore_price"`
				RestoreEarly *prices `json:"soft_restore_price"`
			} `json:"prices"`
		} `json:"results"`
	}
	if err := c.look(ctx, "/tlds", url.Values{"extensions": names, "with_price": {"true"}, "limit": {number(len(names))}}, &out); err != nil {
		return nil, err
	}
	all := make([]registrar.Ending, len(names))
	for i, name := range names {
		all[i] = registrar.Ending{Name: name, Cannot: "Openprovider does not have this ending."}
		for _, r := range out.Results {
			if r.Name != name {
				continue
			}
			e := registrar.Ending{
				Name: name, EarlyDays: r.EarlyDays, RestoreDays: r.BackInDays, MovesByCode: r.Code,
				Signs: r.Signs && (len(r.Kinds) == 0 || slices.Contains(r.Kinds, ecdsa)),
			}
			for to, from := range map[**money.Amount]*prices{
				&e.Register: r.Prices.Create, &e.Renew: r.Prices.Renew, &e.Move: r.Prices.Transfer, &e.Restore: r.Prices.Restore, &e.RestoreEarly: r.Prices.RestoreEarly,
			} {
				a, err := from.amount()
				if err != nil {
					return nil, err
				}
				*to = a
			}
			switch {
			case r.Status != "" && r.Status != active:
				e.Cannot = "Openprovider does not sell this ending now."
			case r.Min > 1:
				e.Cannot = fmt.Sprintf("This ending is sold for %d years at least, and Innkeeper sells domains by the year.", r.Min)
			case !r.Renews:
				e.Cannot = "At Openprovider, this ending can only renew by itself."
			case e.Register == nil || e.Renew == nil:
				e.Cannot = "Openprovider does not say what this ending costs."
			default:
				var err error
				if e.Asks, e.Cannot, err = c.asks(ctx, name); err != nil {
					return nil, err
				}
			}
			all[i] = e
		}
	}
	return all, nil
}

// Fits implements registrar.Registrar.
func (c *Client) Fits(h registrar.Holder, ending string) error {
	if _, number, _ := registrar.StreetParts(h.Street); number == "" {
		return fmt.Errorf("%w: Openprovider wants the number of a house in each address", registrar.ErrRefused)
	}
	return registrar.Answered(h, ending)
}

// handle returns the name under which Openprovider knows a holder, and makes one if there is
// none. A holder with the same details gets the same one again, also after a lost answer.
func (c *Client) handle(ctx context.Context, h registrar.Holder, ending string) (string, error) {
	if err := c.Fits(h, ending); err != nil {
		return "", err
	}
	street, no, suffix := registrar.StreetParts(h.Street)
	country, town, rest := registrar.PhoneParts(h.Phone)
	in := map[string]any{
		"name":         map[string]string{"first_name": h.FirstName, "last_name": h.LastName},
		"company_name": h.Firm, "email": h.Email, "locale": map[string]string{"de": "de_DE"}[h.Language],
		"address": map[string]string{"street": street, "number": no, "suffix": suffix, "zipcode": h.Postcode, "city": h.City, "state": h.Region, "country": h.Country},
		"phone":   map[string]string{"country_code": country, "area_code": town, "subscriber_number": rest},
	}
	if h.Language != "de" {
		in["locale"] = "en_GB"
	}
	switch ending {
	case "us":
		in["extension_additional_data"] = []any{map[string]any{"name": ending, "data": map[string]string{
			"nexus_category": h.Answers[registrar.AsksUSNexus], "applicant_purpose": h.Answers[registrar.AsksUSPurpose],
		}}}
	case "eu":
		if of := h.Answers[registrar.AsksEUCitizenship]; of != "" && !registrar.InEU(h.Country) {
			in["extension_additional_data"] = []any{map[string]any{"name": ending, "data": map[string]string{"country_of_citizenship": of}}}
		}
	}
	// JSON has the keys of a map in order, so the same holder has the same mark.
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	mark := "innkeeper " + hex.EncodeToString(sum[:12])
	var known struct {
		Results []struct {
			Handle   string `json:"handle"`
			Comments string `json:"comments"`
			Deleted  bool   `json:"is_deleted"`
		} `json:"results"`
	}
	if err := c.look(ctx, "/customers", url.Values{"comment_pattern": {mark}, "limit": {"10"}}, &known); err != nil {
		return "", err
	}
	for _, r := range known.Results {
		if r.Comments == mark && !r.Deleted && r.Handle != "" {
			return r.Handle, nil
		}
	}
	in["comments"] = mark
	var made struct {
		Handle string `json:"handle"`
	}
	if err := c.do(ctx, http.MethodPost, "/customers", nil, in, &made); err != nil {
		return "", err
	}
	if made.Handle == "" {
		return "", fmt.Errorf("%w: it gives no name to a holder", registrar.ErrLater)
	}
	return made.Handle, nil
}

type nameServer struct {
	Name string `json:"name"`
	Nr   int    `json:"seq_nr"`
}

func nameServers(names []string) []nameServer {
	all := make([]nameServer, len(names))
	for i, n := range names {
		all[i] = nameServer{Name: n, Nr: i + 1}
	}
	return all
}

// The states of a domain that the reference names. All others are on the way to one of them.
const (
	active  = "ACT"
	failed  = "FAI"
	deleted = "DEL"
)

func state(s string, gone bool) registrar.State {
	switch {
	case s == deleted || gone:
		return registrar.StateEnded
	case s == active:
		return registrar.StateActive
	case s == failed:
		return registrar.StateFailed
	}
	return registrar.StateMoving
}

func (c *Client) place(ctx context.Context, path string, o registrar.Order) (registrar.Domain, error) {
	n := split(o.Name)
	h, err := c.handle(ctx, o.Holder, n.Extension)
	if err != nil {
		return registrar.Domain{}, err
	}
	in := map[string]any{
		"domain": n, "period": 1, "autorenew": "off", "owner_handle": h, "admin_handle": h, "tech_handle": h, "billing_handle": h,
		"name_servers": nameServers(o.NameServers),
	}
	if o.Code != "" {
		in["auth_code"] = o.Code
	}
	var out record
	if err := c.do(ctx, http.MethodPost, path, nil, in, &out); err != nil {
		return registrar.Domain{}, err
	}
	d := registrar.Domain{Name: o.Name, State: state(out.Status, false), Ends: moment(out.Renewal), NameServers: o.NameServers, HolderEmail: o.Holder.Email}
	if d.State == registrar.StateMoving && o.Code != "" {
		d.Waits = registrar.WaitsRegistry
	}
	return d, nil
}

// Register implements registrar.Registrar.
func (c *Client) Register(ctx context.Context, o registrar.Order) (registrar.Domain, error) {
	o.Code = ""
	return c.place(ctx, "/domains", o)
}

// Move implements registrar.Registrar.
func (c *Client) Move(ctx context.Context, o registrar.Order) (registrar.Domain, error) {
	d, err := c.place(ctx, "/domains/transfer", o)
	return d, err
}

// amsterdam is the clock by which Openprovider writes its times.
var amsterdam = func() *time.Location {
	l, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		return time.UTC // two hours later at most
	}
	return l
}()

// moment reads a time. Zero for one that is not there, which they write as 0000-00-00 00:00:00.
func moment(text string) time.Time {
	t, err := time.ParseInLocation(time.DateTime, text, amsterdam)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// record is a domain as Openprovider has it.
type record struct {
	ID          int        `json:"id"`
	Domain      domainName `json:"domain"`
	Status      string     `json:"status"`
	Renewal     string     `json:"renewal_date"`
	Since       string     `json:"creation_date"`
	Owner       string     `json:"owner_handle"`
	RestoreBy   string     `json:"restorable_until"`
	Autorenew   string     `json:"autorenew"`
	Locked      bool       `json:"is_locked"`
	Lockable    bool       `json:"is_lockable"`
	Deleted     bool       `json:"is_deleted"`
	NameServers []struct {
		Name string `json:"name"`
	} `json:"name_servers"`
	CanModifyOwner bool   `json:"modify_owner_allowed"`
	CanTrade       bool   `json:"trade_allowed"`
	ProofEmail     string `json:"verification_email_name"`
}

func (r record) domain() registrar.Domain {
	d := registrar.Domain{
		Name: r.Domain.String(), State: state(r.Status, r.Deleted), Ends: moment(r.Renewal), Since: moment(r.Since), RestoreBy: moment(r.RestoreBy),
		Locked: r.Locked, Lockable: r.Lockable, RenewsItself: r.Autorenew == "on", HolderEmail: r.ProofEmail,
	}
	for _, s := range r.NameServers {
		d.NameServers = append(d.NameServers, strings.ToLower(strings.TrimSuffix(s.Name, ".")))
	}
	return d
}

// find returns the record of a domain. If there are some, as somebody had it here before, it is
// the one that lives, or the last one.
func (c *Client) find(ctx context.Context, name string) (record, error) {
	var best *record
	for _, gone := range []string{"false", "true"} {
		var out struct {
			Results []record `json:"results"`
		}
		if err := c.look(ctx, "/domains", url.Values{"full_name": {name}, "is_deleted": {gone}, "with_verification_email": {"true"}, "limit": {"100"}}, &out); err != nil {
			return record{}, err
		}
		rank := func(r *record) int {
			return map[registrar.State]int{registrar.StateActive: 3, registrar.StateMoving: 2, registrar.StateEnded: 1}[state(r.Status, r.Deleted)]
		}
		for i := range out.Results {
			r := &out.Results[i]
			if r.Domain.String() != name {
				continue
			}
			if best == nil || rank(r) > rank(best) || rank(r) == rank(best) && r.ID > best.ID {
				best = r
			}
		}
		if best != nil && rank(best) > 1 {
			break
		}
	}
	if best == nil {
		return record{}, registrar.ErrGone
	}
	return *best, nil
}

// Look implements registrar.Registrar.
func (c *Client) Look(ctx context.Context, name string) (registrar.Domain, error) {
	r, err := c.find(ctx, name)
	if err != nil {
		return registrar.Domain{}, err
	}
	d := r.domain()
	if d.State != registrar.StateActive {
		return d, nil
	}
	if d.Ends.IsZero() {
		return d, fmt.Errorf("%w: it does not say until when %s is registered", registrar.ErrLater, name)
	}
	var out struct {
		Results []struct {
			Domain    string `json:"domain"`
			Email     string `json:"email"`
			Status    string `json:"status"`
			Suspended bool   `json:"is_suspended"`
			By        string `json:"expiration_date"`
		} `json:"results"`
	}
	if err := c.look(ctx, "/customers/verifications/emails/domains", url.Values{"domain": {name}, "limit": {"10"}}, &out); err != nil {
		return d, err
	}
	for _, v := range out.Results {
		if !strings.EqualFold(v.Domain, name) {
			continue
		}
		d.HolderEmail = cmp.Or(v.Email, d.HolderEmail)
		switch {
		case v.Suspended:
			d.Proof = registrar.ProofLate
		case v.Status == "verified":
			d.Proof = registrar.ProofGiven
		case v.Status == "in progress", v.Status == "not verified", v.Status == "failed":
			d.Proof, d.ProofBy = registrar.ProofOpen, moment(v.By)
		}
	}
	return d, nil
}

// List implements registrar.Registrar.
func (c *Client) List(ctx context.Context, page int) ([]registrar.Domain, bool, error) {
	var out struct {
		Results []record `json:"results"`
		Total   int      `json:"total"`
	}
	if err := c.look(ctx, "/domains", url.Values{"limit": {number(perPage)}, "offset": {number(page * perPage)}, "order_by.id": {"asc"}}, &out); err != nil {
		return nil, false, err
	}
	all := make([]registrar.Domain, len(out.Results))
	for i, r := range out.Results {
		all[i] = r.domain()
	}
	return all, len(all) > 0 && (page+1)*perPage < out.Total, nil
}

// act does something with a domain of the account.
func (c *Client) act(ctx context.Context, name, method, what string, in map[string]any) error {
	r, err := c.find(ctx, name)
	if err != nil {
		return err
	}
	return c.actOn(ctx, r, method, what, in)
}

func (c *Client) actOn(ctx context.Context, r record, method, what string, in map[string]any) error {
	in["id"], in["domain"] = r.ID, r.Domain
	return c.do(ctx, method, "/domains/"+number(r.ID)+what, nil, in, nil)
}

// Renew implements registrar.Registrar. Openprovider renews twice if it is asked twice, and
// takes nothing back. So it is asked just before how long the domain lasts.
func (c *Client) Renew(ctx context.Context, name string, ends time.Time) error {
	r, err := c.find(ctx, name)
	if err != nil {
		return err
	}
	now := moment(r.Renewal)
	if now.IsZero() {
		return fmt.Errorf("%w: it does not say until when %s is registered", registrar.ErrLater, name)
	}
	if now.After(ends.AddDate(0, 0, 60)) {
		return registrar.ErrRenewed
	}
	return c.actOn(ctx, r, http.MethodPost, "/renew", map[string]any{"period": 1})
}

// Restore implements registrar.Registrar. Openprovider has one call for both times, and takes what it
// says in its list of endings.
func (c *Client) Restore(ctx context.Context, name string, _ bool) error {
	return c.act(ctx, name, http.MethodPost, "/restore", map[string]any{})
}

// GiveBack implements registrar.Registrar.
func (c *Client) GiveBack(ctx context.Context, name string) error {
	r, err := c.find(ctx, name)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodDelete, "/domains/"+number(r.ID), url.Values{"domain.name": {r.Domain.Name}, "domain.extension": {r.Domain.Extension}}, nil, nil)
}

// SetNameServers implements registrar.Registrar.
func (c *Client) SetNameServers(ctx context.Context, name string, servers []string) error {
	return c.act(ctx, name, http.MethodPut, "", map[string]any{"name_servers": nameServers(servers)})
}

// SetKeys implements registrar.Registrar.
func (c *Client) SetKeys(ctx context.Context, name string, keys []registrar.Key) error {
	list := []map[string]any{}
	for _, k := range keys {
		list = append(list, map[string]any{"flags": k.Flags, "protocol": k.Protocol, "alg": k.Algorithm, "pub_key": k.PublicKey})
	}
	// There is a switch for DNSSEC, too. It is for zones that are with Openprovider.
	return c.act(ctx, name, http.MethodPut, "", map[string]any{"dnssec_keys": list})
}

// SetLock implements registrar.Registrar.
func (c *Client) SetLock(ctx context.Context, name string, locked bool) error {
	return c.act(ctx, name, http.MethodPut, "", map[string]any{"is_locked": locked})
}

// SetHolder implements registrar.Registrar.
func (c *Client) SetHolder(ctx context.Context, name string, h registrar.Holder) error {
	r, err := c.find(ctx, name)
	if err != nil {
		return err
	}
	if !r.CanModifyOwner {
		// Some registries want an order of its own for it, and money.
		return fmt.Errorf("%w: another holder is an order of its own at this registry (trade possible: %t)", registrar.ErrCannot, r.CanTrade)
	}
	handle, err := c.handle(ctx, h, r.Domain.Extension)
	if err != nil {
		return err
	}
	return c.actOn(ctx, r, http.MethodPut, "", map[string]any{"owner_handle": handle, "admin_handle": handle, "tech_handle": handle, "billing_handle": handle})
}

// HolderOf implements registrar.Registrar.
func (c *Client) HolderOf(ctx context.Context, name string) (registrar.Holder, error) {
	r, err := c.find(ctx, name)
	if err != nil {
		return registrar.Holder{}, err
	}
	if r.Owner == "" {
		return registrar.Holder{}, fmt.Errorf("%w: it does not say whose %s is", registrar.ErrCannot, name)
	}
	var out struct {
		Name struct {
			First  string `json:"first_name"`
			Prefix string `json:"prefix"`
			Last   string `json:"last_name"`
		} `json:"name"`
		Company string `json:"company_name"`
		Email   string `json:"email"`
		Locale  string `json:"locale"`
		Address struct {
			Street  string `json:"street"`
			Number  string `json:"number"`
			Suffix  string `json:"suffix"`
			Zip     string `json:"zipcode"`
			City    string `json:"city"`
			State   string `json:"state"`
			Country string `json:"country"`
		} `json:"address"`
		Phone struct {
			Country    string `json:"country_code"`
			Area       string `json:"area_code"`
			Subscriber string `json:"subscriber_number"`
		} `json:"phone"`
	}
	if err := c.look(ctx, "/customers/"+url.PathEscape(r.Owner), nil, &out); err != nil {
		return registrar.Holder{}, err
	}
	a, p := out.Address, out.Phone
	h := registrar.Holder{
		FirstName: out.Name.First, LastName: strings.TrimSpace(out.Name.Prefix + " " + out.Name.Last), Firm: out.Company,
		Street: strings.TrimSpace(a.Street + " " + a.Number + a.Suffix), Postcode: a.Zip, City: a.City, Region: a.State, Country: strings.ToUpper(a.Country),
		Email: out.Email, Language: "en",
	}
	h.Phone, _ = registrar.Phone(p.Country + " " + p.Area + " " + p.Subscriber) // or none
	if strings.HasPrefix(out.Locale, "de") {
		h.Language = "de"
	}
	return h, nil
}

// Code implements registrar.Registrar.
func (c *Client) Code(ctx context.Context, name string) (string, error) {
	r, err := c.find(ctx, name)
	if err != nil {
		return "", err
	}
	var out struct {
		Code string `json:"auth_code"`
	}
	about := url.Values{"domain.name": {r.Domain.Name}, "domain.extension": {r.Domain.Extension}}
	err = c.look(ctx, "/domains/"+number(r.ID)+"/authcode", about, &out)
	if errors.Is(err, registrar.ErrCannot) || err == nil && out.Code == "" {
		// Some registries do not tell it, and make a new one instead.
		err = c.do(ctx, http.MethodPost, "/domains/"+number(r.ID)+"/authcode/reset", nil, map[string]any{"id": r.ID, "domain": r.Domain, "auth_code_type": "external"}, &out)
	}
	if err != nil {
		return "", err
	}
	if out.Code == "" {
		return "", registrar.ErrCannot
	}
	return out.Code, nil
}

// Remind implements registrar.Registrar.
func (c *Client) Remind(ctx context.Context, d registrar.Domain) error {
	if d.HolderEmail == "" {
		return registrar.ErrCannot
	}
	return c.do(ctx, http.MethodPost, "/customers/verifications/emails/restart", nil, map[string]string{"email": d.HolderEmail, "language": "en"}, nil)
}
