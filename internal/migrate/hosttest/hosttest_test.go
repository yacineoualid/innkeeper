// SPDX-License-Identifier: AGPL-3.0-only

package hosttest

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNew: on each day of a year, both halves are of one host, with what the check needs.
func TestNew(t *testing.T) {
	for n := 0; n < 365; n += 90 {
		day := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
		h, err := New(day, 200)
		if err != nil {
			t.Errorf("%s: %v", day.Format(time.DateOnly), err)
			continue
		}
		if len(h.Accounts) != 200 {
			t.Errorf("%s: there are %d accounts", day.Format(time.DateOnly), len(h.Accounts))
		}
		names, domains, resellers, theirs, suspended := map[string]bool{}, map[string]bool{}, map[string]bool{}, 0, 0
		for _, a := range h.Accounts {
			if names[a.User] {
				t.Errorf("%s: two accounts are called %s", day.Format(time.DateOnly), a.User)
			}
			names[a.User] = true
			for _, d := range slices.Concat([]string{a.Domain}, a.Addons, a.Parked) {
				if domains[d] {
					t.Errorf("%s: two accounts have %s", day.Format(time.DateOnly), d)
				}
				domains[d] = true
			}
			if a.Owner != "root" {
				resellers[a.Owner] = true
				theirs++
			}
			if a.Suspended {
				suspended++
			}
			if a.Service != 0 {
				if s := h.Books.Services[a.Service-1]; s.User != a.User || s.Domain != a.Domain {
					t.Errorf("%s: account %s is service %d, which has %s", day.Format(time.DateOnly), a.User, a.Service, s.User)
				}
			}
		}
		for r := range resellers {
			if !names[r] {
				t.Errorf("%s: the reseller %s has no account", day.Format(time.DateOnly), r)
			}
		}
		if len(resellers) < 2 || theirs < 15 || suspended == 0 || !names[h.Wrong.Taken] || !names[h.Wrong.Tied] || h.Wrong.Lost == 0 {
			t.Errorf("%s: %d resellers have %d accounts, %d are suspended, and wrong is %+v", day.Format(time.DateOnly), len(resellers), theirs, suspended, h.Wrong)
		}
		active := 0
		for _, d := range h.Books.Domains {
			if d.Status == "Active" {
				active++
			}
			if (d.Status == "Active") != d.Ends.After(day) {
				t.Errorf("%s: %s is %s, and ends on %s", day.Format(time.DateOnly), d.Name, d.Status, d.Ends.Format(time.DateOnly))
			}
		}
		if active < 20 {
			t.Errorf("%s: %d domains are registered", day.Format(time.DateOnly), active)
		}
		if n == 0 {
			again, err := New(day, 200)
			if err != nil {
				t.Fatal(err)
			}
			// But for the keys of certificates, which are new each time.
			for _, x := range slices.Concat(h.Accounts, again.Accounts) {
				maps.DeleteFunc(x.Files, func(name, _ string) bool { return strings.HasPrefix(name, "apache_tls/") })
			}
			if !reflect.DeepEqual(h.Accounts, again.Accounts) || !reflect.DeepEqual(h.Books.Invoices, again.Books.Invoices) {
				t.Error("the second time, it is another host")
			}
			t.Logf("%d clients, %d services, %d bills, %d domains", len(h.Books.Clients), len(h.Books.Services), len(h.Books.Invoices), len(h.Books.Domains))
		}
	}
}
