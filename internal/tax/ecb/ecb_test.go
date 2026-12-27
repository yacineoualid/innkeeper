// SPDX-License-Identifier: AGPL-3.0-only

package ecb_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/tax/ecb"
)

// answer has the form of the bank's, with rates that are made up.
const answer = `<?xml version="1.0" encoding="UTF-8"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><gesmes:subject>Reference rates</gesmes:subject><gesmes:Sender><gesmes:name>European Central Bank</gesmes:name></gesmes:Sender><Cube><Cube time="2026-12-24"><Cube currency="USD" rate="1.1703"/><Cube currency="IDR" rate="19876.55"/></Cube><Cube time="2026-12-23"><Cube currency="USD" rate="1.17"/><Cube currency="GBP" rate="0.86733"/></Cube></Cube></gesmes:Envelope>`

func TestRates(t *testing.T) {
	body, status := answer, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := &ecb.Client{URL: srv.URL}
	got, err := c.Rates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range got {
		all = append(all, r.Day.Format("01-02")+r.Currency)
	}
	if strings.Join(all, " ") != "12-24USD 12-24IDR 12-23USD 12-23GBP" || got[0].Millionths != 1170300 || got[1].Millionths != 19876550000 || got[3].Millionths != 867330 {
		t.Errorf("they are %v", got)
	}
	for _, bad := range []string{"", "<html>", strings.Replace(answer, "1.1703", "-1", 1), strings.Replace(answer, "1.1703", "0", 1), strings.Replace(answer, "2026-12-24", "yesterday", 1), `<a><Cube></Cube></a>`} {
		body = bad
		if _, err := c.Rates(t.Context()); !errors.Is(err, ecb.ErrLater) {
			t.Errorf("%.40q gives %v", bad, err)
		}
	}
	body, status = answer, http.StatusServiceUnavailable
	if _, err := c.Rates(t.Context()); !errors.Is(err, ecb.ErrLater) {
		t.Errorf("a bank that is closed gives %v", err)
	}
}
