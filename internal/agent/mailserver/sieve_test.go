// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"testing"

	"github.com/yacineoualid/innkeeper/internal/maild"
)

func TestRules(t *testing.T) {
	const begin = header + `require ["envelope", "fileinto", "mailbox", "relational", "comparator-i;ascii-numeric"];
`
	for name, tc := range map[string]struct {
		rule maild.Rule
		want string
	}{
		"everything comes in": {maild.Rule{}, begin},
		"the usual": {maild.Rule{Junk: 6}, begin + `if allof (exists "X-Innkeeper-Spam", header :value "ge" :comparator "i;ascii-numeric" "X-Innkeeper-Spam" "6") {
  fileinto :create "Junk";
  stop;
}
`},
		"with lists": {maild.Rule{Junk: 4, Allow: []string{"example.com", "x@example.net"}, Block: []string{`a"b@example.org`, "example.org"}}, begin + `if anyof (address :all :is "From" ["a\"b@example.org"],
  address :domain :is "From" ["example.org"],
  address :domain :matches "From" ["*.example.org"],
  envelope :all :is "from" ["a\"b@example.org"],
  envelope :domain :is "from" ["example.org"],
  envelope :domain :matches "from" ["*.example.org"]) {
  fileinto :create "Junk";
  stop;
}
if allof (header :is "X-Innkeeper-From" "verified", anyof (address :all :is "From" ["x@example.net"],
  address :domain :is "From" ["example.com"],
  address :domain :matches "From" ["*.example.com"])) {
  stop;
}
if allof (exists "X-Innkeeper-Spam", header :value "ge" :comparator "i;ascii-numeric" "X-Innkeeper-Spam" "4") {
  fileinto :create "Junk";
  stop;
}
`},
	} {
		if got := rules(tc.rule); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}
