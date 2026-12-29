// SPDX-License-Identifier: AGPL-3.0-only

package inside

import (
	"net/netip"
	"slices"
	"testing"
)

func TestReach(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("5.9.1.2"), netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("2a01:4f8::2")}
	for to, want := range map[string][2]error{ // without a word about private networks, and with it
		"9.9.9.9:443":              {},
		"9.9.9.9:8443":             {},
		"[2620:fe::fe]:443":        {},
		"[64:ff9b::909:909]:443":   {},
		"5.9.1.2:443":              {},
		"5.9.1.2:5432":             {ErrHere, ErrHere},
		"[::ffff:5.9.1.2]:8443":    {ErrHere, ErrHere},
		"[2a01:4f8::2]:22":         {ErrHere, ErrHere},
		"[2a01:4f8::2]:443":        {},
		"10.0.0.5:443":             {ErrInside, nil},
		"10.0.0.5:8443":            {ErrHere, ErrHere},
		"10.0.0.6:8443":            {ErrInside, nil},
		"192.168.1.10:443":         {ErrInside, nil},
		"100.64.0.9:443":           {ErrInside, nil},
		"[fd12:3456::1]:443":       {ErrInside, nil},
		"[64:ff9b::a00:6]:443":     {ErrInside, nil},
		"127.0.0.1:443":            {ErrHere, ErrHere},
		"127.8.8.8:443":            {ErrHere, ErrHere},
		"[::1]:443":                {ErrHere, ErrHere},
		"[::ffff:127.0.0.1]:443":   {ErrHere, ErrHere},
		"[64:ff9b::7f00:1]:443":    {ErrHere, ErrHere},
		"169.254.169.254:443":      {ErrNever, ErrNever},
		"[64:ff9b::a9fe:a9fe]:443": {ErrNever, ErrNever},
		"[fd00:ec2::254]:443":      {ErrNever, ErrNever},
		"100.100.100.200:443":      {ErrNever, ErrNever},
		"168.63.129.16:443":        {ErrNever, ErrNever},
		"[fe80::1%eth0]:443":       {ErrNever, ErrNever},
		"0.0.0.0:443":              {ErrNever, ErrNever},
		"0.1.2.3:443":              {ErrNever, ErrNever},
		"[::]:443":                 {ErrNever, ErrNever},
		"224.0.0.1:443":            {ErrNever, ErrNever},
		"255.255.255.255:443":      {ErrNever, ErrNever},
		"240.0.0.1:443":            {ErrNever, ErrNever},
		"[ff02::1]:443":            {ErrNever, ErrNever},
		"[2002:7f00:1::]:443":      {ErrNever, ErrNever},
		"[2001:0:a00:1::]:443":     {ErrNever, ErrNever},
		"192.0.2.1:443":            {ErrNever, ErrNever},
		"[64:ff9b:1::7f00:1]:443":  {ErrNever, ErrNever},
		"[2001:db8::1]:443":        {ErrNever, ErrNever},
	} {
		for i, private := range []bool{false, true} {
			if got := reach(netip.MustParseAddrPort(to), private, own); got != want[i] { //nolint:errorlint // the very one
				t.Errorf("%s, %t: %v, want %v", to, private, got, want[i])
			}
		}
	}
	if mine, err := ownAddresses(); err != nil || !slices.Contains(mine, netip.MustParseAddr("127.0.0.1")) {
		t.Errorf("this machine has %v, %v", mine, err)
	}
}

// TestControl: what looks harmless by its name is looked at once it has an address.
func TestControl(t *testing.T) {
	for address, want := range map[string]error{"8.8.8.8:587": nil, "127.0.0.1:25": ErrHere, "10.0.0.6:587": ErrInside, "169.254.169.254:587": ErrNever, "localhost:25": ErrNever} {
		if got := Control(t.Context(), "tcp", address, nil); got != want { //nolint:errorlint // the very one
			t.Errorf("%s: %v, want %v", address, got, want)
		}
	}
}
