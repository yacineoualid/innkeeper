// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"fmt"
	"net/netip"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// ledFrom are the addresses of an old server that leads visitors and mail on to a project here
// (ADR-0064). They are believed about whom they have something from, so a word that is no
// address of another machine is an error.
func ledFrom(texts []string) ([]netip.Addr, error) {
	if len(texts) > edgeapi.MaxVia {
		return nil, fmt.Errorf("an old server with %d addresses has more than %d", len(texts), edgeapi.MaxVia)
	}
	var out []netip.Addr
	for _, t := range texts {
		a, err := netip.ParseAddr(t)
		if err != nil || !edgeapi.Leads(a) {
			return nil, fmt.Errorf("%q is not the address of an old server", t)
		}
		out = append(out, a)
	}
	return out, nil
}
