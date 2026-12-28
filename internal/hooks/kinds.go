// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import "slices"

// Kind is something that can happen.
type Kind struct {
	// ID is what programs know it by. It stays (ADR-0057, decision 8).
	ID string
	// About says it for people.
	About string
}

// trial is the kind of an event that did not happen.
const trial = "trial"

// kinds are all of them. The triggers of migration 00131 write them, and api/ names them for others.
var kinds = []Kind{
	{"customer.created", "There is a new customer: the staff added them, or they ordered"},
	{"customer.changed", "A customer has another name"},
	{"customer.removed", "A customer is gone"},
	{"project.created", "There is a new project"},
	{"project.changed", "A project has other limits, or another plan"},
	{"project.moved", "A project is somebody else's now"},
	{"project.suspended", "A project is suspended"},
	{"project.resumed", "A suspended project runs again"},
	{"project.removed", "A project is removed from its server"},
	{"project.restored", "A removed project is back"},
	{"site.created", "There is a new site"},
	{"site.removed", "A site is removed"},
	{"site.restored", "A removed site is back"},
	{"order.waiting", "An order waits until the staff has looked at it"},
	{"order.accepted", "An order is accepted, and the customer has what they ordered"},
	{"order.refused", "The staff refused an order, or whoever ordered took it back"},
	{"order.lapsed", "Nobody paid an accepted order in time"},
	{"subscription.started", "A customer has something new of what you sell"},
	{"subscription.changed", "Another product or price took the place of what a customer had. The ID is that of the new one"},
	{"subscription.ending", "It is settled when something ends"},
	{"subscription.goes_on", "It does not end after all"},
	{"subscription.ended", "Something of what a customer had has ended"},
	{"bill.issued", "There is a new bill"},
	{"bill.settled", "Nothing is owed on a bill any more: it was paid, credited or written off"},
	{"bill.reopened", "Something is owed on a bill again, such as after a debit that the bank took back"},
	{"credit_note.issued", "There is a new credit note"},
	{"payment.received", "Money came in"},
	{"payment.taken_back", "A payment was none after all, such as one that the bank took back. The ID is that of the entry which says so"},
	{"refund.made", "Money went back to a customer"},
	{"domain.registered", "A customer has a domain through you: it is registered, or has moved here"},
	{"domain.renewed", "A domain is renewed"},
	{"domain.ran_out", "A domain ran out, and leads nowhere"},
	{"domain.recovered", "A domain that ran out is back"},
	{"domain.failed", "A domain could not be had"},
	{"domain.ended", "A domain is not with you any more"},
	{"ticket.opened", "There is a new ticket"},
	{"ticket.customer_wrote", "A customer wrote something more"},
	{"ticket.answered", "The staff answered"},
	{"ticket.closed", "A ticket is closed"},
	{"ticket.removed", "A ticket is deleted. Whoever has a copy deletes it, too"},
	{"backup.incomplete", "A backup lacks something"},
	{"backup.failed", "A backup failed"},
	{"alert.began", "Something is wrong"},
	{"alert.ended", "It is right again"},
}

// Kinds returns all of them, in the order in which people read them.
func Kinds() []Kind { return slices.Clone(kinds) }

func isKind(id string) bool {
	return slices.ContainsFunc(kinds, func(k Kind) bool { return k.ID == id })
}
