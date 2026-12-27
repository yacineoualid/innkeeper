// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
)

// TestInside: what customers' projects reach in a server's own network is only what somebody
// opens, and has nothing to do with whether the firewall is on.
func TestInside(t *testing.T) {
	h := newHarness(t, "web")
	open := func(all ...string) error {
		req := &firewallv1.SetInsideAddressesRequest{NodeId: h.node.String()}
		for _, a := range all {
			address, note, _ := strings.Cut(a, "|")
			req.Addresses = append(req.Addresses, &firewallv1.InsideAddress{Address: address, Note: note})
		}
		_, err := h.svc.SetInsideAddresses(h.ctx(), req)
		return err
	}
	if got := h.get(); len(got.GetInside()) != 0 || got.GetCustomers() {
		t.Errorf("at first %v", got)
	}
	before, generation := h.spec()
	if err := open(" 10.0.0.5 | The database ", "10.0.7.3/24"); err != nil {
		t.Fatal(err)
	}
	now, next := h.spec()
	if !slices.Equal(now.GetInside(), []string{"10.0.0.5", "10.0.7.0/24"}) || next != generation+1 || h.woken == 0 {
		t.Errorf("the server is told %v, generation %d after %d", now, next, generation)
	}
	// Nothing was chosen about the firewall itself, so one that is off stays so.
	if !now.GetChosenAt().AsTime().Equal(before.GetChosenAt().AsTime()) || now.GetCautious() != before.GetCautious() || len(h.asked) != 0 {
		t.Errorf("the firewall changed: %v, before %v", now, before)
	}
	if got := h.get().GetInside(); len(got) != 2 || got[0].GetNote() != "The database" || got[1].GetAddress() != "10.0.7.0/24" {
		t.Errorf("the page has %v", got)
	}
	// Other settings of the firewall leave them as they are.
	if err := h.set(false); err != nil {
		t.Fatal(err)
	}
	if now, _ = h.spec(); len(now.GetInside()) != 2 {
		t.Errorf("after another change, the server is told %v", now)
	}

	for in, says := range map[string]string{
		"192.0.2.7": "projects reach it already", "169.254.169.254": "tell a server about itself", "db": "is not an address", "10.0.0.9|two\nlines": "in one line", "10.0.0.9|" + strings.Repeat("x", 101): "at most 100",
	} {
		if err := open(in); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v, want %q", in, err, says)
		}
	}
	if err := open("10.0.0.5", "10.0.0.5"); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("twice: %v", err)
	}
	if err := open(slices.Repeat([]string{"10.0.0.5"}, 51)...); err == nil || !strings.Contains(err.Error(), "at most 50") {
		t.Errorf("many: %v", err)
	}
	if err := open(); err != nil {
		t.Fatal(err)
	}
	if now, _ = h.spec(); len(now.GetInside()) != 0 {
		t.Errorf("closed again, the server is told %v", now)
	}
	var said string
	if err := h.st.Pool().QueryRow(bg, "SELECT string_agg(details->>'addresses', '; ' ORDER BY id) FROM audit_events WHERE action = $1", audit.ActionInsideChanged).Scan(&said); err != nil || said != "10.0.0.5, 10.0.7.0/24; " {
		t.Errorf("audited %q, %v", said, err)
	}
	if _, err := h.st.Pool().Exec(bg, "INSERT INTO organizations (name, kind, created_at) VALUES ('Anna', 'customer', now())"); err != nil {
		t.Fatal(err)
	}
	if !h.get().GetCustomers() {
		t.Error("the page does not know that there are customers")
	}
}
