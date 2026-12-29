// SPDX-License-Identifier: AGPL-3.0-only

// Package suspend names the reasons for which a project is suspended (ADR-0044, ADR-0050). A
// project can have several of them at a time, and goes on once none is left.
package suspend

import (
	"context"
	"net/netip"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Kind is what a reason is about.
type Kind string

// These are the kinds, those first that people should read first.
const (
	// Staff is for what the staff wrote.
	Staff Kind = "staff"
	// Reseller is for what the reseller wrote who looks after the customer (ADR-0068). Only they take
	// it away.
	Reseller Kind = "reseller"
	// Above is for a project that stands still because of the reseller who looks after its customer.
	// The staff take it away, or a payment does.
	Above Kind = "above"
	// Fraud is for a bank that says that the owner of the card did not pay (ADR-0052). It ends
	// once the staff say that all is well.
	Fraud Kind = "fraud"
	// Elsewhere is for what the program says in which it was sold (ADR-0065). It ends once that
	// says so.
	Elsewhere Kind = "elsewhere"
	// Unpaid is for a bill that was not paid. It ends with the payment.
	Unpaid Kind = "unpaid"
	// Ended is for a product that has ended.
	Ended Kind = "ended"
)

// NewFor is how long a customer from the shop is new (ADR-0052, decision 9): from the first
// payment on, or from the last time that something was wrong.
const NewFor = 30 * 24 * time.Hour

// Set is SetFor for a reason that is a text alone.
func Set(ctx context.Context, q *db.Queries, id uuid.UUID, kind Kind, reason string, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.HostingAccount, error) {
	return SetFor(ctx, q, id, kind, Why{Text: reason}, by, ip, now)
}

// SetFor gives a project a reason to be suspended, or without a text takes the one of this kind
// away, and writes that to the audit log. The project goes on once no reason is left. The
// caller holds its lock, and lets its server know. By is nil for Innkeeper itself.
func SetFor(ctx context.Context, q *db.Queries, id uuid.UUID, kind Kind, why Why, by *uuid.UUID, ip *netip.Addr, now time.Time) (a db.HostingAccount, err error) {
	action, reason := audit.ActionAccountResumed, why.Text
	details := map[string]string{"kind": string(kind)}
	if reason != "" {
		action, details["reason"] = audit.ActionAccountSuspended, reason
		if why.Ground != "" {
			details["ground"] = string(why.Ground)
		}
		if why.Basis != "" {
			details["basis"] = why.Basis
		}
		err = q.SaveSuspension(ctx, db.SaveSuspensionParams{
			AccountID: id, Kind: string(kind), Now: now, By: by, Reason: reason,
			Ground: string(why.Ground), Basis: why.Basis, Because: why.Because, Found: string(why.Found), ForGood: why.ForGood,
		})
		if err == nil && (kind == Staff || kind == Fraud) {
			// Whoever is new stays so for longer.
			err = q.StaysNew(ctx, db.StaysNewParams{AccountID: id, Until: now.Add(NewFor)})
		}
	} else if _, err = q.DeleteSuspension(ctx, db.DeleteSuspensionParams{AccountID: id, Kind: string(kind)}); err == nil && kind == Ended {
		err = q.ForgetEnded(ctx, id)
	}
	if err != nil {
		return a, err
	}
	left, err := q.ListSuspensions(ctx, []uuid.UUID{id})
	if err != nil {
		return a, err
	}
	if len(left) > 0 {
		// Whoever looks at the project reads the first one first.
		first := left[0].Suspension
		a, err = q.SuspendHostingAccount(ctx, db.SuspendHostingAccountParams{ID: id, Now: now, By: first.By, Reason: first.Reason})
	} else {
		a, err = q.ResumeHostingAccount(ctx, db.ResumeHostingAccountParams{ID: id, Now: now})
	}
	if err != nil {
		return a, err
	}
	details["name"] = a.Name
	if reason == "" && len(left) > 0 {
		details["stays_suspended"] = left[0].Suspension.Kind
	}
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: action, ActorUserID: by, ActorIP: ip, TargetType: "hosting_account", TargetID: id.String(), Details: details,
	})
	return a, err
}
