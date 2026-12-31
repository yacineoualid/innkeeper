// SPDX-License-Identifier: AGPL-3.0-only

package sellers

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// These two tests stand for the rule that nothing is said about money without saying whose (ADR-0069). A
// query that forgets it, or a call, is right on every installation with one seller, and on no other.

// root is that of the repository.
const root = "../.."

// inGo calls f with each Go file below a folder of the repository that is no test.
func inGo(t *testing.T, folder string, f func(path string, file *ast.File, set *token.FileSet)) {
	t.Helper()
	set := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(root, folder), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		f(path, file, set)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestCallsNameTheSeller: Go does not mind if a field is left out, and an empty ID is nobody's.
func TestCallsNameTheSeller(t *testing.T) {
	with := map[string]bool{}
	inGo(t, "internal/store/db", func(_ string, file *ast.File, _ *token.FileSet) {
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || !strings.HasSuffix(spec.Name.Name, "Params") {
				return true
			}
			if s, ok := spec.Type.(*ast.StructType); ok {
				for _, f := range s.Fields.List {
					if f.Names[0].Name == "SellerID" {
						with[spec.Name.Name] = true
					}
				}
			}
			return false
		})
	})
	if len(with) < 80 {
		t.Fatalf("only %d queries ask for a seller", len(with))
	}
	calls := 0
	for _, folder := range []string{"internal", "cmd"} {
		inGo(t, folder, func(path string, file *ast.File, set *token.FileSet) {
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				of, ok := lit.Type.(*ast.SelectorExpr)
				if !ok || !with[of.Sel.Name] {
					return true
				}
				calls++
				if !slices.ContainsFunc(lit.Elts, func(e ast.Expr) bool {
					kv, ok := e.(*ast.KeyValueExpr)
					if !ok {
						return false
					}
					key, ok := kv.Key.(*ast.Ident)
					return ok && key.Name == "SellerID"
				}) {
					t.Errorf("%s: %s without a seller", strings.TrimPrefix(set.Position(lit.Pos()).String(), root+"/"), of.Sel.Name)
				}
				return true
			})
		})
	}
	if calls < 80 {
		t.Errorf("only %d calls say whose", calls)
	}
}

// aboutMoney are the tables that say of which seller they are, or lead to one.
var aboutMoney = strings.Fields(`agreements bank_entries bank_tables billing_problems billing_settings buyers cancellations
	domain_endings domain_renewal_rules domain_settings domains ended_projects fraud_warnings gateway_disputes gateway_entries
	gateway_payouts gateway_refunds income_ends income_marks income_months invoice_emails invoice_lines invoice_papers invoice_series
	invoice_taxes invoices keep_links late_bills late_projects late_resellers late_sums ledger_entries ledger_movements left_out
	lost_payments new_sites order_domains order_texts orders pay_links payers payment_attempts payment_services price_changes
	price_offers product_extras product_prices product_words products registrars renewal_notices seller_taxes sellers shop_settings
	subscriptions tax_rates term_versions term_words terms unsold_domains unwelcome us_tax_reports vouchers ways_to_pay withdrawals`)

// ofAll are the queries that are about several sellers at once, and why that is right.
var ofAll = map[string]string{
	// Jobs that go through all of something, and ask for the seller of each.
	"NewCancellations": "a job", "SitesToMake": "a job", "NextSiteToMake": "a job",
	"OrdersToForget": "a job", "OrdersInReview": "a job", "OrdersToGiveBack": "a job", "RefusedToForget": "a job",
	"PaidProjects": "a job", "ConnectedServices": "a job",
	// What is deleted once it is old enough, by the same days for all.
	"DeleteOldCancellations": "by its age", "DeleteOldWithdrawals": "by its age", "DropOldWays": "by its age", "DropOldKeepLinks": "by its age",
	"EndedUnwelcome": "by its own day",
	// After a backup, nobody knows what any of them has done since.
	"HoldLetters": "after a backup", "HoldAutomaticBilling": "after a backup", "CloseShopAfterRestore": "after a backup", "HoldNumbers": "after a backup",
	"MissedPayments": "after a backup",
	// So that nobody is flooded, or tries out cards, at one address after the other.
	"CountCancellationsOf": "a limit", "CountWithdrawalsOf": "a limit", "TriedCardsFrom": "a limit",
	// Whether the installation can become a personal one again.
	"HasIssuedInvoices": "of the installation", "CountLivingSubscriptions": "of the installation",
	// Only the first seller has domains.
	"ForgetCodes": "domains", "DomainsToTend": "domains", "NextDomain": "domains", "DomainsToMoveTo": "domains", "DomainsNoticed": "domains",
	"ToldOfNoticed": "domains", "DomainsWithOtherKeys": "domains", "PlaceDomainEndings": "domains", "DomainsThatNeed": "domains", "RegistrarsThatNeed": "domains",
	// Whoever has a domain here, nobody else can get it.
	"OldBillingDomains": "domains",
	// The servers get ready for new sites, whoever sells these.
	"AnyShopOpen": "of the servers",
	// A map by the ID of a product, for whoever has these IDs.
	"ProductWordsIn": "by product",
	// Of one product, or one voucher.
	"OrderedWith": "by one of two",
}

// TestQueriesNameTheSeller: a query about money says whose, or is about something that is one seller's.
func TestQueriesNameTheSeller(t *testing.T) {
	about := regexp.MustCompile(`\b(?:FROM|JOIN|UPDATE|INTO)\s+(?:` + strings.Join(aboutMoney, "|") + `)\b`)
	comment := regexp.MustCompile(`--[^\n]*`)
	// One row, or those of a thing whose ID is there: a bill, a customer, an account with Stripe. What is
	// inserted names such a thing, too, or else its column would be empty. An ID that can be left out names
	// nothing.
	named := regexp.MustCompile(`\b\w*(?:id|key|token|number|link_hash|name)\s*=\s*(?:@|\$\d|ANY)|\bINSERT INTO\b`)
	files, err := filepath.Glob(filepath.Join(root, "internal/store/queries/*.sql"))
	if err != nil || len(files) < 60 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	left, found := map[string]bool{}, 0
	for name := range ofAll {
		left[name] = true
	}
	for _, path := range files {
		b, err := os.ReadFile(path) //nolint:gosec // a file of the repository
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range strings.Split(string(b), "-- name: ")[1:] {
			name, body, _ := strings.Cut(q, "\n")
			name, _, _ = strings.Cut(name, " ")
			body = comment.ReplaceAllString(body, "")
			if !about.MatchString(body) {
				continue
			}
			found++
			switch says := strings.Contains(body, "seller") || named.MatchString(body); {
			case left[name] && says && !strings.Contains(body, "seller"):
				// It names something, and is about all of it all the same.
			case left[name] && says:
				t.Errorf("%s: %s names a seller, and is on the list of those that do not", filepath.Base(path), name)
			case !left[name] && !says:
				t.Errorf("%s: %s is about money, and does not say whose. If it is about all sellers, say why in ofAll", filepath.Base(path), name)
			}
			delete(left, name)
		}
	}
	for name := range left {
		t.Errorf("%s is on the list, and no query about money", name)
	}
	if found < 300 {
		t.Errorf("only %d queries are about money", found)
	}
}
