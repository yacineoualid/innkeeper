// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"strconv"

	"github.com/yacineoualid/innkeeper/internal/migrate/form"
)

// checks compares sums within a database. They show whether we understand
// what the columns mean, and not only what they look like.
type checks struct {
	invoices map[int64]*invoiceSums
	credit   map[int64]Amount // of each client, as the client has it
	credits  map[int64]Amount // of each client, as the log of credits has it
	products map[int64]bool
	services []serviceLink
	seen     map[string]bool
}

type invoiceSums struct {
	there                               bool
	subtotal, credit, tax, total, items Amount
	paid                                Amount
	status                              string
	hasItems                            bool
}

type serviceLink struct{ client, product int64 }

func newChecks() checks {
	return checks{
		invoices: map[int64]*invoiceSums{}, credit: map[int64]Amount{}, credits: map[int64]Amount{}, products: map[int64]bool{}, seen: map[string]bool{},
	}
}

func number(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func amount(s string) Amount {
	a, _ := ParseAmount(s)
	return a
}

func (c *checks) invoice(id int64) *invoiceSums {
	i := c.invoices[id]
	if i == nil {
		i = &invoiceSums{}
		c.invoices[id] = i
	}
	return i
}

func (c *checks) row(table string, get func(string) string) {
	switch table {
	case "tblclients":
		c.credit[number(get("id"))] = amount(get("credit"))
	case "tblcredit":
		c.credits[number(get("clientid"))] += amount(get("amount"))
	case "tblproducts":
		c.products[number(get("id"))] = true
	case "tblhosting":
		c.services = append(c.services, serviceLink{number(get("userid")), number(get("packageid"))}) //nolint:misspell // WHMCS calls it that
	case "tblinvoices":
		i := c.invoice(number(get("id")))
		i.there = true
		i.subtotal, i.credit, i.total = amount(get("subtotal")), amount(get("credit")), amount(get("total"))
		i.tax = amount(get("tax")) + amount(get("tax2"))
		i.status = get("status")
	case "tblinvoiceitems":
		i := c.invoice(number(get("invoiceid")))
		i.items += amount(get("amount"))
		i.hasItems = true
	case "tblaccounts":
		if id := number(get("invoiceid")); id != 0 {
			c.invoice(id).paid += amount(get("amountin")) - amount(get("amountout"))
		}
	default:
		return
	}
	c.seen[table] = true
}

func (c *checks) notes() []string {
	var out []string
	add := func(what string, good, all int64) {
		if all > 0 {
			out = append(out, what+": "+form.Share(good, all))
		}
	}
	var n, total, withItems, items, included, paidN, paid int64
	for id, i := range c.invoices {
		if !i.there || id == 0 {
			continue
		}
		n++
		if i.total == i.subtotal+i.tax-i.credit {
			total++
		}
		if i.hasItems {
			withItems++
			switch i.items {
			case i.subtotal:
				items++
			case i.subtotal + i.tax:
				included++
			}
		}
		if i.status == "Paid" {
			paidN++
			if i.paid == i.total {
				paid++
			}
		}
	}
	add("the total of an invoice is its subtotal and taxes, less the credit", total, n)
	add("the subtotal of an invoice is the sum of its lines", items, withItems)
	add("the sum of its lines has the taxes in it", included, withItems)
	add("a paid invoice has payments for exactly its total", paid, paidN)
	if c.seen["tblcredit"] {
		var good int64
		for id, have := range c.credit {
			if c.credits[id] == have {
				good++
			}
		}
		add("the credit of a client is the sum of the log", good, int64(len(c.credit)))
	}
	var client, product int64
	for _, s := range c.services {
		if _, ok := c.credit[s.client]; ok {
			client++
		}
		if c.products[s.product] {
			product++
		}
	}
	add("the client of a service is there", client, int64(len(c.services)))
	add("the product of a service is there", product, int64(len(c.services)))
	return out
}
