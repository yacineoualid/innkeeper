// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWritten(t *testing.T) {
	for s, want := range map[string]struct {
		is    string
		whole bool
	}{
		"$2645.80 USD":            {is: "2645.80"},
		"$2,645.80 USD":           {is: "2645.80"},
		"2.645,80 €":              {is: "2645.80"},
		"€1.234.567,89":           {is: "1234567.89"},
		"&euro;12.00":             {is: "12.00"},
		"&#8364;12.00":            {is: "12.00"},
		"Rs. 1,00,000.00":         {is: "100000.00"},
		"kr. 12,00":               {is: "12.00"},
		"-$5.00 USD":              {is: "-5.00"},
		"$-5.00 USD":              {is: "-5.00"},
		"¥1,234 JPY":              {is: "1234.00", whole: true},
		"0 HUF":                   {is: "0.00", whole: true},
		"0.00":                    {is: "0.00"},
		"1 234,50 kr":             {is: "1234.50"},
		"12.5":                    {},
		"USD":                     {},
		"":                        {},
		"12 of 13.00":             {},
		"1:20.00":                 {},
		"99999999999999999999.00": {},
	} {
		a, whole, ok := written(s)
		if ok != (want.is != "") || ok && (a.String() != want.is || whole != want.whole) {
			t.Errorf("%q: %v, %v, %v", s, a, whole, ok)
		}
	}
}

func TestAsk(t *testing.T) {
	type answer struct {
		status int
		body   string
	}
	const good = `{"result":"success","id":7,"client":{"id":7,"credit":"3.50","notes":"The password is swordfish"},"stats":{"dueinvoicesbalance":"$1,002.80 USD","creditbalance":"$3.50 USD"}}`
	for name, c := range map[string]struct {
		answer  answer
		said    Said
		refused string
		fails   string
	}{
		"as it is":                 {answer: answer{200, good}, said: Said{Owed: 10_028_000, Credit: 35_000}},
		"numbers as texts":         {answer: answer{200, `{"result":"success","client":{"id":"7","credit":0},"stats":{"dueinvoicesbalance":12.5,"creditbalance":0}}`}, refused: "does not say what a client owes"},
		"without cents":            {answer: answer{200, `{"result":"success","client":{"id":"7","credit":"0.40"},"stats":{"dueinvoicesbalance":"¥13"}}`}, said: Said{Owed: 130_000, Whole: true, Credit: 4_000}},
		"credit only written out":  {answer: answer{200, `{"result":"success","client":{"id":7},"stats":{"dueinvoicesbalance":"0,00 €","creditbalance":"1.000,00 €"}}`}, said: Said{Credit: 10_000_000}},
		"credit without cents":     {answer: answer{200, `{"result":"success","client":{"id":7},"stats":{"dueinvoicesbalance":"¥0","creditbalance":"¥12"}}`}, refused: "does not say what credit a client has: ¥12"},
		"no sums":                  {answer: answer{200, `{"result":"success","client":{"id":7,"credit":"0.00"},"stats":[]}`}, refused: "does not say what a client owes: nothing"},
		"somebody else":            {answer: answer{200, strings.Replace(good, `"client":{"id":7`, `"client":{"id":8`, 1)}, refused: "somebody else"},
		"gone":                     {answer: answer{200, `{"result":"error","message":"Client Not Found"}`}, said: Said{Gone: true}},
		"a key that does not hold": {answer: answer{403, `{"result":"error","message":"Authentication Failed"}`}, refused: "WHMCS says: Authentication Failed"},
		"a long and strange word":  {answer: answer{403, `{"result":"error","message":"a\u0000\n<b>` + strings.Repeat("x", 300) + `"}`}, refused: "WHMCS says: a <b>xxx"},
		"a page":                   {answer: answer{200, `<html>Hello</html>`}, refused: "does not answer as WHMCS does (HTTP 200)"},
		"not there":                {answer: answer{404, `{"message":"Not found"}`}, refused: "does not answer as WHMCS does (HTTP 404)"},
		"somewhere else":           {answer: answer{302, ""}, refused: "somewhere else"},
		"too much":                 {answer: answer{200, `{"result":"success","client":{"id":7,"credit":"0.00"},"stats":{"dueinvoicesbalance":"$1.00"},"x":"` + strings.Repeat("x", mostSaid) + `"}`}, refused: "does not answer as WHMCS does"},
		"tired":                    {answer: answer{503, good}, fails: "503"},
		"too often":                {answer: answer{429, good}, fails: "429"},
	} {
		t.Run(name, func(t *testing.T) {
			var asked string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				asked = r.Method + " " + r.URL.String() + " " + string(b)
				w.Header().Set("Location", "https://elsewhere.example/")
				w.WriteHeader(c.answer.status)
				_, _ = io.WriteString(w, c.answer.body)
			}))
			defer srv.Close()
			d := Door{URL: srv.URL + "/billing/", Identifier: "id&", Secret: "s=1", HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
			said, err := d.Ask(context.Background(), 7)
			if asked != "POST /billing/includes/api.php action=GetClientsDetails&clientid=7&identifier=id%26&responsetype=json&secret=s%3D1&stats=true" {
				t.Errorf("it asked %s", asked)
			}
			var no RefusedError
			switch {
			case c.refused != "":
				if !errors.As(err, &no) || !strings.Contains(no.Why, c.refused) || len(no.Why) > 300 {
					t.Errorf("got %v", err)
				}
			case c.fails != "":
				if err == nil || errors.As(err, &no) || !strings.Contains(err.Error(), c.fails) {
					t.Errorf("got %v", err)
				}
			case err != nil || said != c.said:
				t.Errorf("got %+v, %v", said, err)
			}
		})
	}
}

func TestAgrees(t *testing.T) {
	a := func(s string) Amount {
		x, ok := ParseAmount(s)
		if !ok {
			t.Fatal(s)
		}
		return x
	}
	for _, c := range []struct {
		said         Said
		owed, credit string
		want         bool
	}{
		{Said{Owed: a("12.50"), Credit: a("1")}, "12.50", "1.00", true},
		{Said{Owed: a("12.50"), Credit: a("1")}, "12.51", "1.00", false},
		{Said{Owed: a("12.50"), Credit: a("1")}, "12.50", "1.01", false},
		{Said{Owed: a("13"), Whole: true}, "12.50", "0", true},
		{Said{Owed: a("13"), Whole: true}, "13.49", "0", true},
		{Said{Owed: a("13"), Whole: true}, "13.50", "0", false},
		{Said{Gone: true}, "0", "0", false},
	} {
		if got := c.said.Agrees(a(c.owed), a(c.credit)); got != c.want {
			t.Errorf("%+v, and %s with %s: %v", c.said, c.owed, c.credit, got)
		}
	}
}
