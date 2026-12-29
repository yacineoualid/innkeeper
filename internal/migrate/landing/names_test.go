// SPDX-License-Identifier: AGPL-3.0-only

package landing

import (
	"slices"
	"testing"
)

func TestRename(t *testing.T) {
	names := map[string]string{"anna_shop": "bakery_shop", "anna_blog": "bakery_blog", "bakery_shop": "x_shop"}
	for in, want := range map[string]string{
		"define('DB_NAME', 'anna_shop');":                                   "define('DB_NAME', 'bakery_shop');",
		"DB_DATABASE=anna_shop\nDB_USERNAME=anna_blog\n":                    "DB_DATABASE=bakery_shop\nDB_USERNAME=bakery_blog\n",
		"mysql://anna_shop:pw@localhost/anna_shop?x=anna_blog":              "mysql://bakery_shop:pw@localhost/bakery_shop?x=bakery_blog",
		"mysql:host=localhost;dbname=anna_shop;charset=utf8":                "mysql:host=localhost;dbname=bakery_shop;charset=utf8",
		"SELECT * FROM `anna_shop`.`users`":                                 "SELECT * FROM `bakery_shop`.`users`",
		"anna_shop2 my_anna_shop anna_shop.sql anna_shop-old \xe9anna_shop": "",
		"/home/anna_shop/x": "/home/bakery_shop/x", "anna": "", "": "", "anna_shop": "bakery_shop",
	} {
		got, found := Rename([]byte(in), names)
		if want == "" {
			if string(got) != in || found != nil {
				t.Errorf("%q became %q, with %q", in, got, found)
			}
			continue
		}
		if string(got) != want || len(found) == 0 {
			t.Errorf("%q became %q, with %q", in, got, found)
		}
	}
	// Each name changes once, even if the new one is an old one, too.
	if got, found := Rename([]byte("bakery_shop anna_shop"), names); string(got) != "x_shop bakery_shop" || !slices.Equal(found, []string{"anna_shop", "bakery_shop"}) {
		t.Errorf("%q, %q", got, found)
	}
	if got, found := Rename([]byte("anna_shop"), nil); string(got) != "anna_shop" || found != nil {
		t.Errorf("%q, %q", got, found)
	}
}
