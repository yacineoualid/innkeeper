// SPDX-License-Identifier: AGPL-3.0-only

package inside

import (
	"net/netip"
	"strings"
	"testing"
)

func TestIs(t *testing.T) {
	for a, want := range map[string]bool{
		"10.1.2.3": true, "172.16.0.1": true, "172.32.0.1": false, "192.168.1.1": true, "100.64.0.1": true, "169.254.169.254": true, "168.63.129.16": true, "168.63.129.17": false,
		"224.0.0.251": true, "255.255.255.255": true, "192.0.2.10": false, "1.1.1.1": false, "127.0.0.1": false, "::ffff:10.0.0.1": true,
		"fd00:ec2::254": true, "fe80::1%eth0": true, "ff02::fb": true, "2001:db8::1": false, "::1": false,
	} {
		if got := Is(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}

func TestCheck(t *testing.T) {
	for in, want := range map[string]string{
		" 10.0.0.5 ": "10.0.0.5", "10.0.5.7/24": "10.0.5.0/24", "10.0.0.0/8": "10.0.0.0/8", "100.101.102.103": "100.101.102.103", "fd12:3456::/48": "fd12:3456::/48", "::ffff:10.0.0.1": "10.0.0.1",
	} {
		if got, err := Check(in); got != want || err != nil {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for in, says := range map[string]string{
		"db.internal": "is not an address", "10.0.0.5:3306": "is not an address", "": "is not an address", "10.0.0.0/40": "is not an address", "fe80::1%eth0": "is not an address",
		"192.0.2.7": "is not in a private network", "0.0.0.0/0": "tell a server", "8.0.0.0/7": "is not in a private network", "127.0.0.1": "is not in a private network",
		"169.254.169.254": "tell a server", "169.254.1.0/24": "tell a server", "100.64.0.0/10": "tell a server", "168.63.129.16": "tell a server", "fd00::/8": "tell a server", "fe80::/64": "tell a server",
		"224.0.0.251": "all machines", "255.255.255.255": "all machines", "ff02::1": "all machines",
	} {
		if got, err := Check(in); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %q, %v, want %q", in, got, err, says)
		}
	}
}

func TestDistinct(t *testing.T) {
	var out []string
	for _, p := range Distinct(networks("10.0.5.0/24", "10.0.0.0/8", "10.0.0.0/16", "192.168.1.1/32", "10.0.5.7/32", "192.168.1.1/32", "11.0.0.1/32")) {
		out = append(out, Text(p))
	}
	if got := strings.Join(out, " "); got != "10.0.0.0/8 11.0.0.1 192.168.1.1" {
		t.Error(got)
	}
	four, six := Closed()
	if len(Distinct(four)) != len(four) || len(Distinct(six)) != len(six) {
		t.Error("what is closed overlaps")
	}
}
