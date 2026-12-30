// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
)

func (h *harness) report() string {
	h.t.Helper()
	got, err := h.s.SaveOldBillingReport(h.ctx, &oldbillingv1.SaveOldBillingReportRequest{})
	h.ok("save the report", err)
	if !strings.HasSuffix(got.GetFileName(), ".md") {
		h.t.Errorf("the file is called %s", got.GetFileName())
	}
	return got.GetText()
}

// TestReportWithoutNames: a made-up host leaves WHMCS, and each name of it is a word that nothing else has. None of them is in
// the report, and no amount, and it still says how it went.
func TestReportWithoutNames(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if n := f.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") && n != "source.go" && n != "report.go" {
			if _, err := source.Open(n); err != nil {
				t.Errorf("%s is not among the sources: %v", n, err)
			}
		}
	}
	h := moves(t)
	if got := h.report(); !strings.Contains(got, "- It is not here, or not any more\n") {
		t.Errorf("before anything was read: %s", got)
	}
	host := usual(2, 80)
	h.world(host)
	h.stops(host)
	p := h.program(host)
	h.ok("ask", h.ask(p, "very-secret"))
	h.ok("a round", h.s.AskRound(t.Context()))
	try := h.report()
	h.exec(`UPDATE old_words SET problem = 'WHMCS says: Mr zwqxkvbnmp may not ask for this.'`)
	h.comes()
	h.exec(`UPDATE old_clients SET state = 'not', problem = 'Something else came with it that is of Mr zwqxkvbnmp. This is not known here.' WHERE client = (SELECT min(client) FROM old_clients)`)
	text := h.report()

	words := []string{"zwqxkvbnmp"}
	for _, n := range host.Names() {
		words = append(words, strings.FieldsFunc(strings.ToLower(n), func(c rune) bool { return (c < 'a' || c > 'z') && (c < '0' || c > '9') })...)
	}
	// Words that made-up products and tickets have, and that we have as well.
	ours := regexp.MustCompile(`^(small|large|reseller|hosting|domain|please|password|service|street|private|company|limited|program|number|money|which|there|their|other|again|every|bills?|email|about|still|first|years?|months?|client|account|works?|website|register|secret|renewal|nobody)$`)
	for _, r := range []string{try, text} {
		low := strings.ToLower(r)
		for _, w := range words {
			if len(w) >= 5 && !ours.MatchString(w) && strings.Contains(low, w) {
				t.Errorf("the report has %q", w)
			}
		}
	}
	for c, total := range h.result().Totals {
		if strings.Contains(text, c) {
			t.Errorf("the report names the currency %s", c)
		}
		for _, a := range []string{total.Owed.String(), total.Credit.String(), total.There.String(), total.Here.String()} {
			if len(a) > 5 && strings.Contains(text, strings.TrimSuffix(a, ".00")) {
				t.Errorf("the report has the amount %s", a)
			}
		}
	}
	for _, want := range []string{
		"- WHMCS " + versionKnown.FindString(host.Version) + "\n", "- Clients: " + strconv.Itoa(len(host.Clients)) + "\n", "- Innkeeper understands how it reckons\n", "- Bills of the last year that come out anew: ",
		"- Currency 1: here, it is ", "Clients who are here: ", "- Clients who did not come: 1\n", "## In which words", "×: something else", "- Clients who owe and have what it says: 80 of 80\n", "- WHMCS is stopped\n", "- 1 ×: WHMCS says: …\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	if t.Failed() || testing.Verbose() {
		t.Log(text)
	}
}
