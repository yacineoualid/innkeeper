// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// TestApart: with the first customer's project, the kernel keeps all projects apart, also after the
// next start of the node, and no longer than there is one.
func TestApart(t *testing.T) {
	a := newApart()
	a.root, a.log = t.TempDir(), slog.New(slog.DiscardHandler)
	var said []bool
	var refuse error
	a.kernel = func(on bool) error { said = append(said, on); return refuse }
	unit := filepath.Join(a.root, unitDir, apartUnit)
	link := filepath.Join(a.root, unitDir, "multi-user.target.wants", apartUnit)
	atBoot := func() bool {
		b, err := os.ReadFile(unit) //nolint:gosec // the test's own
		to, lerr := os.Readlink(link)
		if (err == nil) != (lerr == nil) {
			t.Errorf("the unit: %v, its link: %v", err, lerr)
		}
		if err == nil && (to != filepath.Join(unitDir, apartUnit) || !strings.Contains(string(b), "ExecStart=/usr/bin/innkeeperd neighbours\n") || !strings.Contains(string(b), "Before=basic.target ")) {
			t.Errorf("at boot %s:\n%s", to, b)
		}
		return err == nil
	}
	host, anna := limited("host", 100000, nil), limited("anna", 100001, nil)
	keep := func(what string, want []bool, boot bool, objects ...*agentv1.DesiredObject) {
		t.Helper()
		said = nil
		if err := a.keep(objects); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if len(said) != len(want) || len(said) > 0 && said[0] != want[0] || atBoot() != boot {
			t.Errorf("%s: the kernel heard %v, want %v; at boot: %v", what, said, want, atBoot())
		}
	}
	keep("only the host's", nil, false, host, anna)
	anna.GetAccount().OfCustomer = true
	keep("a customer's", []bool{true}, true, host, anna)
	keep("again", []bool{true}, true, host, anna)
	// If the kernel does not take the program away, that is tried again.
	refuse = errors.New("no")
	if err := a.keep([]*agentv1.DesiredObject{host}); err == nil {
		t.Error("it went away")
	}
	refuse = nil
	if err := os.WriteFile(unit, nil, 0o600); err != nil { // it went with the link
		t.Fatal(err)
	}
	anna.Deleted = true
	keep("without them", []bool{false}, false, host, anna)
	keep("and again", nil, false, host)
}

// TestApartProblem: a project on whose server others reach what it opens says so.
func TestApartProblem(t *testing.T) {
	a, _, _, _ := testAccounts(t)
	shop := accountObj("a", "shop", 100000, 1, false)
	a.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == "account" {
			return []*agentv1.DesiredObject{shop}
		}
		return nil
	})
	a.apart = newApart()
	a.apart.root = a.root
	a.apart.kernel = func(bool) error { return errors.New("operation not permitted") }
	if r := a.Apply(bg, shop); r.State != agentv1.ObjectState_OBJECT_STATE_READY {
		t.Errorf("the host's own: %+v", r)
	}
	shop.GetAccount().OfCustomer = true
	if r := a.Apply(bg, shop); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Neighbours" || !strings.Contains(r.Message, "can reach what its programs open there: operation not permitted") {
		t.Errorf("a customer's: %+v", r)
	}
}
