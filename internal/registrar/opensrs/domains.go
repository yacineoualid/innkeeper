// SPDX-License-Identifier: AGPL-3.0-only

package opensrs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar"
)

const (
	domainObject = "DOMAIN"
	// currency is what OpenSRS counts in. No answer says so.
	currency = "USD"
	// atOnce is how many commands go out side by side. They have a limit, and do not say which.
	atOnce = 4
	// perPage is how many domains are listed at once.
	perPage = 100
	yes, no = "1", "0"
)

// Account implements registrar.Registrar.
func (c *Client) Account(ctx context.Context) (registrar.Account, error) {
	out, err := c.look(ctx, "GET_BALANCE", domainObject, "", assoc{})
	if err != nil {
		return registrar.Account{}, err
	}
	a := out.in("attributes")
	all, err := money.Parse(a.text("balance"), currency)
	if err != nil {
		return registrar.Account{}, fmt.Errorf("%w: the balance: %w", registrar.ErrLater, err)
	}
	held, err := money.Parse(a.text("hold_balance"), currency)
	if err != nil {
		return registrar.Account{}, fmt.Errorf("%w: what is set aside: %w", registrar.ErrLater, err)
	}
	if held, err = held.Neg(); err == nil {
		all, err = all.Add(held)
	}
	return registrar.Account{ID: c.Username, Balance: all}, err
}

// each does something for some things side by side, and returns the first error.
func each[T, R any](ctx context.Context, all []T, do func(context.Context, T) (R, error)) ([]R, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	out, places := make([]R, len(all)), make(chan struct{}, atOnce)
	var wait sync.WaitGroup
	for i, one := range all {
		wait.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			if ctx.Err() != nil {
				return
			}
			r, err := do(ctx, one)
			if err != nil {
				cancel(err)
				return
			}
			out[i] = r
		})
	}
	wait.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// Check implements registrar.Registrar.
func (c *Client) Check(ctx context.Context, names []string) ([]registrar.Found, error) {
	return each(ctx, names, func(ctx context.Context, name string) (registrar.Found, error) {
		f := registrar.Found{Name: name, Free: registrar.IsUnknown}
		out, err := c.look(ctx, "LOOKUP", domainObject, name, assoc{})
		switch {
		case errors.Is(err, registrar.ErrKey), errors.Is(err, registrar.ErrAddress), ctx.Err() != nil:
			return f, err
		case err != nil:
			return f, nil //nolint:nilerr // of this one name, nobody can say it now
		}
		switch out.text("response_code") {
		case "210":
			f.Free = registrar.IsFree
			if out.in("attributes").text("reason") == "Premium Name" {
				f.Free = registrar.IsPremium
			}
		case "211", "221":
			f.Free = registrar.IsTaken
		}
		return f, nil
	})
}

// asksMore are endings with rules that Innkeeper does not know: OpenSRS lists them with what
// they need. All others need a holder and nothing else.
var asksMore = strings.Fields("abogado aero ar asia au br ca cat cl coop dk es fi fr hk hu il in it jobs law lv mx my no nu nyc pm pro pt re ro ru scot se sg tf travel uk wf xxx yt za")

// cannot says why an ending is not for sale here.
func cannot(ending string) string {
	last := ending[strings.LastIndexByte(ending, '.')+1:]
	switch {
	case last == "de":
		return "At OpenSRS, .de renews by itself, and whoever sells it has to prove that a holder wants it to end. Take Openprovider for it."
	case slices.Contains(asksMore, last):
		return "This ending asks for more than Innkeeper knows how to ask."
	}
	return ""
}

// Endings implements registrar.Registrar. OpenSRS has no list of prices, so it is asked for
// that of a name that nobody has. It does not say what it costs to get a domain back, nor for
// how long one can.
func (c *Client) Endings(ctx context.Context, names []string) ([]registrar.Ending, error) {
	return each(ctx, names, func(ctx context.Context, name string) (registrar.Ending, error) {
		e := registrar.Ending{Name: name, Cannot: cannot(name), MovesByCode: true}
		if name == "us" {
			e.Asks = []registrar.Question{registrar.AsksUSNexus, registrar.AsksUSPurpose}
		}
		if e.Cannot != "" {
			return e, nil
		}
		sample := "innkeeper-price-" + strings.ToLower(rand.Text()[:12]) + "." + name
		for kind, price := range map[string]**money.Amount{"new": &e.Register, "renewal": &e.Renew, "transfer": &e.Move} {
			out, err := c.look(ctx, "GET_PRICE", domainObject, sample, assoc{"period": "1", "reg_type": kind})
			if errors.Is(err, registrar.ErrCannot) || errors.Is(err, registrar.ErrRefused) {
				if kind != "transfer" {
					e.Cannot = "OpenSRS does not sell this ending for a year: " + err.Error()
				}
				continue
			}
			if err != nil {
				return e, err
			}
			a, err := money.Parse(out.in("attributes").text("price"), currency)
			if err != nil {
				return e, fmt.Errorf("%w: a price: %w", registrar.ErrLater, err)
			}
			*price = &a
		}
		return e, nil
	})
}

// contact is a holder as OpenSRS wants them.
func contact(h registrar.Holder, ending string) assoc {
	country, town, number := registrar.PhoneParts(h.Phone)
	a := assoc{
		"first_name": h.FirstName, "last_name": h.LastName, "org_name": h.Firm, "address1": h.Street, "city": h.City, "state": h.Region,
		"postal_code": h.Postcode, "country": h.Country, "email": h.Email, "phone": country + "." + town + number,
	}
	if h.Firm == "" {
		a["org_name"] = h.FirstName + " " + h.LastName
	}
	switch ending {
	case "eu":
		a["lang"] = h.Language
	case "be":
		a["lang"] = "en" // or Dutch or French
	}
	return a
}

func contacts(h registrar.Holder, ending string) assoc {
	return assoc{"owner": contact(h, ending), "admin": contact(h, ending), "billing": contact(h, ending), "tech": contact(h, ending)}
}

// Fits implements registrar.Registrar.
func (c *Client) Fits(h registrar.Holder, ending string) error {
	if ending == "eu" && !registrar.InEU(h.Country) {
		// The reference does not say where to put a citizenship.
		return fmt.Errorf("%w: through OpenSRS, holders of .eu have to live in the EU, Iceland, Liechtenstein or Norway", registrar.ErrRefused)
	}
	return registrar.Answered(h, ending)
}

// place sends an order for a new domain, or for one that moves here.
func (c *Client) place(ctx context.Context, o registrar.Order, kind string) (assoc, error) {
	_, ending := registrar.Cut(o.Name)
	if err := c.Fits(o.Holder, ending); err != nil {
		return nil, err
	}
	servers := array{}
	for i, s := range o.NameServers {
		servers = append(servers, assoc{"name": s, "sortorder": strconv.Itoa(i + 1)})
	}
	a := assoc{
		"reg_type": kind, "period": "1", "auto_renew": no, "f_lock_domain": yes, "f_whois_privacy": no, "handle": "process", "link_domains": no,
		"contact_set": contacts(o.Holder, ending), "custom_tech_contact": no,
		"custom_nameservers": yes, "nameserver_list": servers,
		// With these, a holder could sign in at OpenSRS. Nobody gets them.
		"reg_username": "ik" + strings.ToLower(rand.Text()[:16]), "reg_password": rand.Text()[:20],
		"messaging_language": o.Holder.Language,
	}
	if kind == "transfer" {
		a["auth_info"], a["custom_transfer_nameservers"], a["owner_confirm_address"] = o.Code, yes, o.Holder.Email
	}
	if ending == "us" {
		a["tld_data"] = assoc{"nexus": assoc{"category": o.Holder.Answers[registrar.AsksUSNexus], "app_purpose": o.Holder.Answers[registrar.AsksUSPurpose]}}
	}
	return c.do(ctx, "SW_REGISTER", domainObject, o.Name, a)
}

// dropPending takes back an order that did not go through, if OpenSRS keeps it to be tried
// again by hand. Innkeeper does that itself, and an order that somebody finds there months
// later would cost money for nothing.
func (c *Client) dropPending(ctx context.Context, out assoc) {
	a := out.in("attributes")
	kept := a.text("forced_pending")
	if kept == "" || kept == no {
		return
	}
	// The reference does not say whether this is the order's number, or only that it is kept.
	id := a.text("id")
	if id == "" {
		id = kept
	}
	_, _ = c.do(ctx, "PROCESS_PENDING", domainObject, "", assoc{"order_id": id, "command": "cancel"}) // if not, it waits there
}

// Register implements registrar.Registrar.
func (c *Client) Register(ctx context.Context, o registrar.Order) (registrar.Domain, error) {
	d := registrar.Domain{Name: o.Name, State: registrar.StateMoving, NameServers: o.NameServers}
	out, err := c.place(ctx, o, "new")
	if err != nil {
		if out != nil {
			c.dropPending(ctx, out)
		}
		if said := new(Error); errors.As(err, &said) && said.Code == "485" {
			said.means = registrar.ErrTaken
		}
		return registrar.Domain{}, err
	}
	if out.text("response_code") == "200" {
		d.State = registrar.StateActive
	}
	return d, nil
}

// Move implements registrar.Registrar.
func (c *Client) Move(ctx context.Context, o registrar.Order) (registrar.Domain, error) {
	out, err := c.place(ctx, o, "transfer")
	if err != nil {
		if out != nil {
			c.dropPending(ctx, out)
		}
		return registrar.Domain{}, err
	}
	return registrar.Domain{Name: o.Name, State: registrar.StateMoving, Waits: registrar.WaitsRegistry}, nil
}

// Renew implements registrar.Registrar.
func (c *Client) Renew(ctx context.Context, name string, ends time.Time) error {
	_, err := c.do(ctx, "RENEW", domainObject, name, assoc{
		"auto_renew": no, "handle": "process", "period": "1", "currentexpirationyear": strconv.Itoa(ends.UTC().Year()),
	})
	return err
}

// Restore implements registrar.Registrar. In the first days after its end, OpenSRS still shows a
// domain, and renews it. After that, it is redeemed, which costs more.
func (c *Client) Restore(ctx context.Context, name string, early bool) error {
	if early {
		all, err := c.get(ctx, name, "all_info")
		if err != nil {
			return err
		}
		ends := day(all.text("expiredate"))
		if ends.IsZero() {
			return fmt.Errorf("%w: it does not say until when %s was registered", registrar.ErrLater, name)
		}
		return c.Renew(ctx, name, ends)
	}
	_, err := c.do(ctx, "REDEEM", domainObject, name, assoc{})
	return err
}

// GiveBack implements registrar.Registrar.
func (c *Client) GiveBack(ctx context.Context, name string) error {
	_, err := c.do(ctx, "REVOKE", domainObject, name, assoc{})
	return err
}

// day reads a time as OpenSRS writes it. It does not say of which zone, and the registries
// that it has it from count in UTC.
func day(text string) time.Time {
	t, err := time.Parse(time.DateTime, text)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (c *Client) get(ctx context.Context, name, kind string) (assoc, error) {
	out, err := c.look(ctx, "GET", domainObject, name, assoc{"type": kind})
	return out.in("attributes"), err
}

// Look implements registrar.Registrar.
func (c *Client) Look(ctx context.Context, name string) (registrar.Domain, error) {
	all, err := c.get(ctx, name, "all_info")
	if errors.Is(err, registrar.ErrGone) || err == nil && !all.yes("sponsoring_rsp") {
		return c.moving(ctx, name)
	}
	if err != nil {
		return registrar.Domain{}, err
	}
	d := registrar.Domain{Name: name, State: registrar.StateActive, Ends: day(all.text("expiredate")), Since: day(all.text("registry_createdate")), RenewsItself: all.yes("auto_renew"), HolderEmail: all.in("contact_set").in("owner").text("email")}
	if d.Ends.IsZero() {
		return d, fmt.Errorf("%w: it does not say until when %s is registered", registrar.ErrLater, name)
	}
	for _, one := range all.list("nameserver_list") {
		if a, ok := one.(assoc); ok {
			d.NameServers = append(d.NameServers, strings.ToLower(a.text("name")))
		}
	}
	status, err := c.get(ctx, name, "status")
	if err != nil {
		return d, err
	}
	d.Locked, d.Lockable = status.yes("lock_state"), status.yes("domain_supports") && status.yes("can_modify")
	out, err := c.look(ctx, "GET_REGISTRANT_VERIFICATION_STATUS", domainObject, name, assoc{})
	if errors.Is(err, registrar.ErrCannot) || errors.Is(err, registrar.ErrRefused) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	d.Proof, d.ProofBy = proof(out.in("attributes"))
	return d, nil
}

// proof reads how it is with the holder's proof.
func proof(a assoc) (registrar.Proof, time.Time) {
	by := day(a.text("verification_deadline"))
	switch a.text("registrant_verification_status") {
	case "verified":
		return registrar.ProofGiven, time.Time{}
	case "suspended":
		return registrar.ProofLate, by
	case "pending", "verifying", "not_verified":
		return registrar.ProofOpen, by
	}
	// "unverified" is of those who never had to, and "admin_reviewing" needs nothing of them.
	return registrar.ProofUnknown, time.Time{}
}

// moving says how it is with a domain that is not in the account: it may be on its way.
func (c *Client) moving(ctx context.Context, name string) (registrar.Domain, error) {
	out, err := c.look(ctx, "CHECK_TRANSFER", domainObject, name, assoc{"check_status": yes, "get_request_address": yes})
	if errors.Is(err, registrar.ErrRefused) || errors.Is(err, registrar.ErrCannot) {
		return registrar.Domain{}, fmt.Errorf("%w (%w)", registrar.ErrGone, err)
	}
	if err != nil {
		return registrar.Domain{}, err
	}
	a := out.in("attributes")
	d := registrar.Domain{Name: name, State: registrar.StateMoving, HolderEmail: a.text("request_address")}
	switch a.text("status") {
	case "pending_owner", "pending_admin":
		d.Waits = registrar.WaitsHolder
	case "pending_registry":
		d.Waits = registrar.WaitsRegistry
	case "completed":
		// It was here, and is not any more, or will be in a moment.
		return registrar.Domain{}, registrar.ErrGone
	case "cancelled":
		d.State, d.Why = registrar.StateFailed, a.text("reason")
	default:
		return registrar.Domain{}, registrar.ErrGone
	}
	return d, nil
}

// List implements registrar.Registrar.
func (c *Client) List(ctx context.Context, page int) ([]registrar.Domain, bool, error) {
	// From ten years after the last day, which is the longest that there is, to a year behind it.
	out, err := c.look(ctx, "GET", domainObject, "", assoc{
		"type": "list", "limit": strconv.Itoa(perPage), "page": strconv.Itoa(page), "min_to_expiry": "-366", "max_to_expiry": "3700",
	})
	if err != nil {
		return nil, false, err
	}
	a := out.in("attributes")
	var all []registrar.Domain
	for _, one := range a.list("ext_results") {
		named, _ := one.(assoc)
		for name := range named {
			x := named.in(name)
			all = append(all, registrar.Domain{
				Name: strings.ToLower(name), State: registrar.StateActive, Ends: day(x.text("expiredate")), Locked: x.yes("lock_state"), RenewsItself: x.yes("auto_renew"),
			})
		}
	}
	return all, a.yes("remainder"), nil
}

// SetNameServers implements registrar.Registrar.
func (c *Client) SetNameServers(ctx context.Context, name string, servers []string) error {
	list := array{}
	for _, s := range servers {
		list = append(list, s)
	}
	_, err := c.do(ctx, "ADVANCED_UPDATE_NAMESERVERS", domainObject, name, assoc{"op_type": "assign", "assign_ns": list})
	return err
}

// SetKeys implements registrar.Registrar. The reference does not name the kind of key that
// Innkeeper makes, so OpenSRS may refuse it. That is ErrCannot.
func (c *Client) SetKeys(ctx context.Context, name string, keys []registrar.Key) error {
	a, list := assoc{}, array{}
	for _, k := range keys {
		list = append(list, assoc{"algorithm": strconv.Itoa(k.Algorithm), "key_tag": strconv.Itoa(k.Tag), "digest_type": "2", "digest": strings.ToLower(k.Digest)})
	}
	if len(list) > 0 {
		a["dnssec"] = list
	}
	_, err := c.do(ctx, "SET_DNSSEC_INFO", domainObject, name, a)
	if len(list) > 0 && errors.Is(err, registrar.ErrRefused) {
		return fmt.Errorf("%w (%w)", registrar.ErrCannot, err)
	}
	return err
}

// modify changes something about one domain.
func (c *Client) modify(ctx context.Context, name, what string, a assoc) error {
	a["data"], a["affect_domains"] = what, no
	out, err := c.do(ctx, "MODIFY", domainObject, name, a)
	if err != nil {
		return err
	}
	// The answer is a success if any domain was changed. This one says how it went for it.
	if one := out.in("attributes").in("details").in(name); one != nil {
		if code := one.text("response_code"); code != "" && !strings.HasPrefix(code, "2") {
			text := strings.Join(strings.Fields(one.text("response_text")), " ")
			return &Error{Code: code, Text: text, means: meaning(code, text)}
		}
	}
	return nil
}

// SetLock implements registrar.Registrar.
func (c *Client) SetLock(ctx context.Context, name string, locked bool) error {
	state := no
	if locked {
		state = yes
	}
	return c.modify(ctx, name, "status", assoc{"lock_state": state})
}

// SetHolder implements registrar.Registrar.
func (c *Client) SetHolder(ctx context.Context, name string, h registrar.Holder) error {
	_, ending := registrar.Cut(name)
	_, err := c.do(ctx, "UPDATE_CONTACTS", domainObject, name, assoc{
		"types": array{"owner", "admin", "billing", "tech"}, "contact_set": contacts(h, ending), "affect_domains": no,
	})
	return err
}

// HolderOf implements registrar.Registrar.
func (c *Client) HolderOf(ctx context.Context, name string) (registrar.Holder, error) {
	all, err := c.get(ctx, name, "owner")
	if err != nil {
		return registrar.Holder{}, err
	}
	o := all.in("contact_set").in("owner")
	h := registrar.Holder{
		FirstName: o.text("first_name"), LastName: o.text("last_name"), Firm: o.text("org_name"),
		Street: strings.Join(strings.Fields(o.text("address1")+" "+o.text("address2")+" "+o.text("address3")), " "), Postcode: o.text("postal_code"), City: o.text("city"), Region: o.text("state"),
		Country: strings.ToUpper(o.text("country")), Email: o.text("email"), Language: "en",
	}
	// People are their own organization there: see contact.
	if h.Firm == strings.TrimSpace(h.FirstName+" "+h.LastName) {
		h.Firm = ""
	}
	number, _, _ := strings.Cut(o.text("phone"), "x") // the extension
	h.Phone, _ = registrar.Phone(number)              // or none
	return h, nil
}

// Code implements registrar.Registrar.
func (c *Client) Code(ctx context.Context, name string) (string, error) {
	a, err := c.get(ctx, name, "domain_auth_info")
	if err != nil {
		return "", err
	}
	if code := a.text("domain_auth_info"); code != "" {
		return code, nil
	}
	return "", registrar.ErrCannot
}

// Remind implements registrar.Registrar.
func (c *Client) Remind(ctx context.Context, d registrar.Domain) error {
	_, err := c.do(ctx, "SEND_REGISTRANT_VERIFICATION_EMAIL", domainObject, d.Name, assoc{})
	return err
}
