// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// oldMail is what a domain with mail that came along has here.
type oldMail struct {
	db.MailDomain
	boxes     map[string]db.MailboxesOfDomainsRow
	addresses map[string][]string
	passwords map[uuid.UUID][]db.MailPassword
}

func (r *arriving) mailNow(ctx context.Context) (map[string]*oldMail, error) {
	domains, err := r.q.ListMailDomains(ctx, db.ListMailDomainsParams{AccountID: r.a.ID})
	if err != nil {
		return nil, err
	}
	out, ids := map[string]*oldMail{}, []uuid.UUID{}
	for _, d := range domains {
		out[d.MailDomain.Name] = &oldMail{MailDomain: d.MailDomain, boxes: map[string]db.MailboxesOfDomainsRow{}, addresses: map[string][]string{}, passwords: map[uuid.UUID][]db.MailPassword{}}
		ids = append(ids, d.MailDomain.ID)
	}
	boxes, err := r.q.MailboxesOfDomains(ctx, ids)
	if err != nil {
		return nil, err
	}
	in := map[uuid.UUID]*oldMail{}
	for _, b := range boxes {
		out[b.Domain].boxes[b.Name], in[b.ID] = b, out[b.Domain]
	}
	passwords, err := r.q.MailPasswordsOfDomains(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, p := range passwords {
		in[p.MailboxID].passwords[p.MailboxID] = append(in[p.MailboxID].passwords[p.MailboxID], p)
	}
	addresses, err := r.q.MailAddressesOfDomains(ctx, ids)
	for _, a := range addresses {
		out[a.Domain].addresses[a.Name] = a.LeadsTo
	}
	return out, err
}

func (r *arriving) mail(ctx context.Context) error {
	here, err := r.mailNow(ctx)
	if err != nil {
		return err
	}
	for _, x := range r.plan.Mail {
		i := slices.IndexFunc(r.had.Mail, func(h plan.MailDomain) bool { return h.Name == x.Name })
		if i < 0 {
			var id uuid.UUID
			made, err := r.try(ctx, plan.Mail, x.Name, func(tx pgx.Tx, q *db.Queries) (err error) {
				id, err = r.mailDomain(ctx, tx, q, x)
				return err
			})
			if err != nil {
				return err
			}
			if !made {
				continue
			}
			here[x.Name] = &oldMail{MailDomain: db.MailDomain{ID: id, Name: x.Name}}
			r.say(plan.Mail, x.Name, plan.New, "Mail for it is taken here once its MX record leads here.")
			i = len(r.had.Mail)
			r.had.Mail = append(r.had.Mail, plan.MailDomain{Name: x.Name})
		}
		r.back(plan.Mail, x.Name)
		if d := here[x.Name]; d != nil {
			if err := r.mailAgain(ctx, &r.had.Mail[i], x, d); err != nil {
				return err
			}
		} // otherwise somebody removed it here
	}
	for _, h := range r.had.Mail {
		said := func(l plan.Line) bool { return l.Part == plan.Mail && l.Name == h.Name }
		if here[h.Name] != nil && !slices.ContainsFunc(r.plan.Mail, func(x plan.MailDomain) bool { return x.Name == h.Name }) && !slices.ContainsFunc(r.plan.Lines, said) {
			r.goes(plan.Mail, h.Name, "It has no mail there any more. What came stays here until you remove it.")
		}
	}
	return nil
}

// mailAgain brings the mailboxes and addresses of a domain up to what they are there.
func (r *arriving) mailAgain(ctx context.Context, h *plan.MailDomain, x plan.MailDomain, d *oldMail) error {
	touched := false
	for _, b := range x.Boxes {
		address := b.Name + "@" + x.Name
		i := slices.IndexFunc(h.Boxes, func(o plan.Mailbox) bool { return o.Name == b.Name })
		if i < 0 {
			var box LandedBox
			made, err := r.try(ctx, plan.Mail, address, func(_ pgx.Tx, q *db.Queries) (err error) {
				if _, is := d.boxes[b.Name]; is {
					return connect.NewError(connect.CodeAlreadyExists, "there is a mailbox of this name here already")
				}
				box, err = r.mailbox(ctx, q, d.ID, x.Name, b)
				return err
			})
			if err != nil {
				return err
			}
			if made {
				h.Boxes, r.out.Boxes, touched = append(h.Boxes, b), append(r.out.Boxes, box), true
				why := "It has its password."
				if b.Hash == "" {
					why = "Its password cannot be taken over: make a new one."
				}
				r.say(plan.Mail, address, plan.New, "%s", why)
			}
			continue
		}
		r.back(plan.Mail, address)
		row, is := d.boxes[b.Name]
		if !is {
			h.Boxes[i] = b
			continue
		}
		changed, err := r.boxAgain(ctx, address, h.Boxes[i], b, row, d.passwords[row.ID])
		if err != nil {
			return err
		}
		touched = touched || changed
		h.Boxes[i] = b
		b.Rules = ""
		r.out.Boxes = append(r.out.Boxes, LandedBox{ID: row.ID, Address: address, Mailbox: b})
	}
	for _, a := range x.Addresses {
		address := a.Name + "@" + x.Name
		i := slices.IndexFunc(h.Addresses, func(o plan.MailAddress) bool { return o.Name == a.Name })
		to, is := d.addresses[a.Name]
		if i >= 0 {
			r.back(plan.Mail, address)
			was := h.Addresses[i].To
			if slices.Equal(was, a.To) || !is {
				h.Addresses[i] = a
				continue
			}
			if !slices.Equal(was, to) {
				h.Addresses[i] = a
				r.say(plan.Mail, address, plan.Changed, "It leads to %s there. Here somebody changed it, and it stays so.", strings.Join(a.To, ", "))
				continue
			}
		}
		made, err := r.try(ctx, plan.Mail, address, func(_ pgx.Tx, q *db.Queries) error {
			if i < 0 && is {
				return connect.NewError(connect.CodeAlreadyExists, "there is an address of this name here already")
			}
			if err := goesRound(ctx, q, a.Name, x.Name, a.To); err != nil {
				return err
			}
			return r.address(ctx, q, d.ID, x.Name, a)
		})
		if err != nil {
			return err
		}
		if !made {
			continue
		}
		touched = true
		if i < 0 {
			h.Addresses = append(h.Addresses, a)
			r.say(plan.Mail, address, plan.New, "It leads to %s.", strings.Join(a.To, ", "))
		} else {
			h.Addresses[i] = a
			r.say(plan.Mail, address, plan.Changed, "It leads to %s now.", strings.Join(a.To, ", "))
		}
	}
	if x.Rest != h.Rest {
		if d.Rest == h.Rest {
			if err := r.q.SetMailRest(ctx, db.SetMailRestParams{ID: d.ID, Rest: x.Rest, Now: r.now}); err != nil {
				return err
			}
			why := "Mail to addresses that do not exist is refused now."
			if x.Rest != "" {
				why = "Mail to addresses that do not exist goes to " + x.Rest + " now."
			}
			r.say(plan.Mail, "all others at "+x.Name, plan.Changed, "%s", why)
			touched = true
		}
		h.Rest = x.Rest
	}
	for _, b := range h.Boxes {
		if _, is := d.boxes[b.Name]; is && !slices.ContainsFunc(x.Boxes, func(o plan.Mailbox) bool { return o.Name == b.Name }) {
			r.goes(plan.Mail, b.Name+"@"+x.Name, "It is no longer there. Here it stays, with its mail, until you remove it.")
		}
	}
	for _, a := range h.Addresses {
		if _, is := d.addresses[a.Name]; is && !slices.ContainsFunc(x.Addresses, func(o plan.MailAddress) bool { return o.Name == a.Name }) {
			r.goes(plan.Mail, a.Name+"@"+x.Name, "It no longer leads to others there. Here it does, until you remove that.")
		}
	}
	if !touched {
		return nil
	}
	if err := r.q.TouchMailDomain(ctx, db.TouchMailDomainParams{ID: d.ID, Now: r.now}); err != nil {
		return err
	}
	return r.s.events.Publish(ctx, r.tx, jobs.Event{Type: EventMailChanged, Subject: d.ID.String()})
}

// boxAgain gives a mailbox the password that it has there now, and more room if it has
// more there.
func (r *arriving) boxAgain(ctx context.Context, address string, h, x plan.Mailbox, row db.MailboxesOfDomainsRow, passwords []db.MailPassword) (bool, error) {
	changed := false
	var said []string
	if x.Hash != h.Hash {
		i := slices.IndexFunc(passwords, func(p db.MailPassword) bool { return p.Name == plan.OldPassword && p.Hash == h.Hash })
		var err error
		switch {
		case x.Hash == "":
			said = append(said, "It has another password there, which cannot be taken over: here it keeps the one that it has.")
		case i >= 0:
			err = r.q.SetMailPassword(ctx, db.SetMailPasswordParams{ID: passwords[i].ID, Hash: x.Hash})
		case h.Hash == "" && len(passwords) < post.MaxPasswords:
			err = r.q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: row.ID, Name: plan.OldPassword, Hash: x.Hash, CreatedBy: r.by, Now: r.now})
		default:
			said = append(said, "It has another password there. Here somebody took the old one out, and so it stays.")
		}
		if err != nil {
			return false, err
		}
		if len(said) == 0 {
			if err := r.written(ctx, r.q, audit.ActionMailPasswordAdded, "mailbox", row.ID, map[string]string{"address": address, "name": plan.OldPassword}); err != nil {
				return false, err
			}
			changed, said = true, append(said, "It has another password there, and has it here, too.")
		}
	}
	if x.Size > h.Size && row.SizeBytes == int64(h.Size) { //nolint:gosec // bounded by the plan package
		if err := r.q.SetMailboxSize(ctx, db.SetMailboxSizeParams{ID: row.ID, SizeBytes: int64(x.Size)}); err != nil { //nolint:gosec // as above
			return false, err
		}
		if err := r.written(ctx, r.q, audit.ActionMailboxChanged, "mailbox", row.ID, map[string]string{"address": address}); err != nil {
			return false, err
		}
		changed = true
	}
	if len(said) > 0 {
		r.say(plan.Mail, address, plan.Changed, "%s", strings.Join(said, " "))
	}
	return changed, nil
}
