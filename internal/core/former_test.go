// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestFormerly(t *testing.T) {
	h, err := newHandler(Config{
		WebAssets: fstest.MapFS{"index.html": {Data: []byte("the app")}, "shop.html": {Data: []byte("the shop")}},
		Formers: func(_ context.Context, n uint64) (string, error) {
			switch n {
			case 3:
				return "a-product", nil
			case 4:
				return "", nil
			}
			return "", errors.New("the database is away")
		},
	}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	ask := func(method, path string) (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, "http://billing.example.com"+path, nil))
		if w.Code == http.StatusFound && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s is kept: %s", path, w.Header().Get("Cache-Control"))
		}
		return w.Code, w.Header().Get("Location")
	}
	for path, want := range map[string]string{
		"/clientarea.php":                                      "/panel",
		"/clientarea.php?action=invoices":                      "/panel/bills",
		"/clientarea.php?action=productdetails&id=7":           "/panel/products",
		"/clientarea.php?action=//evil.example":                "/panel",
		"/billing/clientarea.php?action=domains":               "/panel/domains",
		"/viewinvoice.php?id=90":                               "/panel/bills?old=90",
		"/billing/viewinvoice.php?id=90":                       "/panel/bills?old=90",
		"/viewinvoice.php?id=90%26x=1":                         "/panel/bills",
		"/viewinvoice.php?id=-1":                               "/panel/bills",
		"/viewinvoice.php":                                     "/panel/bills",
		"/dl.php?type=i&id=90":                                 "/panel/bills?old=90",
		"/dl.php?type=d&id=90":                                 "/panel",
		"/cart.php":                                            "/store",
		"/cart.php?gid=2":                                      "/store",
		"/cart.php?a=add&pid=3":                                "/store/order/a-product",
		"/cart.php?a=add&pid=3&billingcycle=annually":          "/store/order/a-product?period=year",
		"/cart.php?a=add&pid=3&billingcycle=x%26voucher%3Dall": "/store/order/a-product",
		"/cart.php?a=add&pid=4":                                "/store",
		"/cart.php?a=add&pid=5":                                "/store",
		"/index.php?rp=/login":                                 "/",
		"/login.php":                                           "/sign-in",
		"/supporttickets.php":                                  "/panel/help",
		"/knowledgebase.php?action=displayarticle&id=4":        "/store/help",
	} {
		if code, to := ask(http.MethodGet, path); code != http.StatusFound || to != want {
			t.Errorf("%s leads to %q with %d, and not to %q", path, to, code, want)
		}
	}
	if code, to := ask(http.MethodHead, "/clientarea.php"); code != http.StatusFound || to != "/panel" {
		t.Errorf("a look at it: %d, %s", code, to)
	}
	for _, path := range []string{"/admin/login.php", "/a/b/clientarea.php", "/wp-admin/index.php", "/wp-login.php", "/modules/gateways/callback/stripe.php", "/clientarea.php/x", "/store/cart.phpx"} {
		if code, to := ask(http.MethodGet, path); code == http.StatusFound {
			t.Errorf("%s leads to %s", path, to)
		}
	}
	if code, _ := ask(http.MethodPost, "/clientarea.php"); code != http.StatusMethodNotAllowed {
		t.Errorf("something is sent there: %d", code)
	}
}
