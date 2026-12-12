// SPDX-License-Identifier: AGPL-3.0-only

package account

import (
	"errors"
	"testing"
)

func TestCheckName(t *testing.T) {
	tests := map[string]bool{
		"abc":               true,
		"shop2":             true,
		"abcdefghijklmnop":  true,
		"ab":                false,
		"abcdefghijklmnopq": false,
		"2shop":             false,
		"Shop":              false,
		"my-shop":           false,
		"my_shop":           false,
		"shop.":             false,
		"":                  false,
		"../etc":            false,
		"root":              false,
		"innkeeper":         false,
		"postgres":          false,
	}
	for name, ok := range tests {
		if err := CheckName(name); (err == nil) != ok {
			t.Errorf("CheckName(%q) = %v, want ok %v", name, err, ok)
		}
	}
	if err := CheckName("admin"); !errors.Is(err, ErrReservedName) {
		t.Errorf("CheckName(admin) = %v, want ErrReservedName", err)
	}
}

func TestCheckUID(t *testing.T) {
	for uid, ok := range map[uint32]bool{0: false, 1000: false, 99999: false, 100000: true, 199999: true, 200000: false} {
		if err := CheckUID(uid); (err == nil) != ok {
			t.Errorf("CheckUID(%d) = %v, want ok %v", uid, err, ok)
		}
	}
}

func TestHome(t *testing.T) {
	if got := Home("shop"); got != "/home/shop" {
		t.Errorf("Home = %q", got)
	}
}
