// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"cmp"
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// usualLead is how many days before a period it is billed, as long as nobody has said it.
const usualLead = 14

// here reads what is in Innkeeper already, for a firm of the host.
func here(ctx context.Context, q *db.Queries, seller db.Seller, b *whmcs.Book, now time.Time) (Here, error) {
	out := Here{Packages: map[string]uuid.UUID{}, Clients: map[string]uuid.UUID{}, Services: map[string]uuid.UUID{}, Domains: map[string]uuid.UUID{}, Accounts: map[string]time.Time{}, Endings: map[string]uuid.UUID{}, Lead: usualLead, Moved: map[int64]Came{}, Became: map[string]uuid.UUID{}}
	customers, err := q.OldBillingCustomers(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, c := range customers {
		x := Customer{ID: c.ID, Name: c.Name, Email: c.Email, Said: c.Said, Other: !c.Theirs, Currency: c.Currency, Resells: c.Resells}
		if c.Country != nil {
			who := sales.TaxBuyer(db.Buyer{Country: *c.Country, Region: *c.Region, Postcode: *c.Postcode, Firm: c.Firm.Bool, TaxNumber: *c.TaxNumber, NumberState: *c.NumberState})
			x.Buyer = &who
		}
		out.Customers = append(out.Customers, x)
	}
	projects, err := q.OldBillingProjects(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range projects {
		out.Projects = append(out.Projects, Project{ID: p.ID, Name: p.Name, Customer: p.CustomerID, Domains: p.Domains, Account: p.Account, Sold: p.Sold})
	}
	if err := made(ctx, q, b, &out); err != nil {
		return out, err
	}
	products, err := q.OldBillingProducts(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, p := range products {
		out.Products = append(out.Products, Product{ID: p.ID, Name: p.Name, Kind: p.Kind, Plan: cmp.Or(p.PlanID, p.ResellerPlanID)})
	}
	plans, err := q.OldBillingPlans(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range plans {
		out.Plans = append(out.Plans, Plan(p))
	}
	reselling, err := q.OldBillingResellerPlans(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range reselling {
		out.Reselling = append(out.Reselling, Plan(p))
	}
	packages, err := q.OldBillingPackages(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range packages {
		out.Packages[p.Name] = *p.PlanID
	}
	domains, err := q.OldBillingDomains(ctx)
	if err != nil {
		return out, err
	}
	for _, d := range domains {
		out.Domains[d.Name] = d.CustomerID
	}
	unsold, err := q.OldBillingUnsold(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, u := range unsold {
		out.Accounts[u.Name] = u.EndsAt.UTC().Truncate(24 * time.Hour)
	}
	endings, err := q.OldBillingEndings(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, e := range endings {
		out.Endings[e.Name] = e.ProductID
	}
	clients, err := q.OldClientsHere(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, c := range clients {
		out.Moved[c.Client] = Came{Customer: c.CustomerID, At: c.CameAt}
	}
	became, err := q.ListOldProducts(ctx, seller.ID)
	if err != nil {
		return out, err
	}
	for _, p := range became {
		out.Became[p.Key] = p.ProductID
	}
	taxed, err := sales.TaxationOf(ctx, q, seller, now)
	if err != nil {
		return out, err
	}
	out.Tax = taxed.For
	set, err := q.GetBillingSettings(ctx, seller.ID)
	if err == nil {
		out.Lead = int(set.LeadDays)
	} else if !store.IsNotFound(err) {
		return out, err
	}
	return out, nil
}

// made finds what a program such as the module for WHMCS has made here. If there are several, it is the one that knows the
// most services of this database.
func made(ctx context.Context, q *db.Queries, b *whmcs.Book, out *Here) error {
	services, err := q.OldBillingServices(ctx)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, s := range b.Services {
		there[number(s.ID)] = true
	}
	knows, best := map[uuid.UUID]int{}, uuid.Nil
	for _, s := range services {
		if there[s.Number] {
			if knows[s.ProgramID]++; best == uuid.Nil || knows[s.ProgramID] > knows[best] {
				best = s.ProgramID
			}
		}
	}
	if best == uuid.Nil {
		return nil
	}
	for _, s := range services {
		if s.ProgramID == best {
			out.Services[s.Number] = s.ProjectID
		}
	}
	clients, err := q.OldBillingClients(ctx)
	if err != nil {
		return err
	}
	for _, c := range clients {
		if c.ProgramID == best {
			out.Clients[c.Number] = c.CustomerID
		}
	}
	return nil
}
