// SPDX-License-Identifier: AGPL-3.0-only

// Command tedb asks the European Commission's database "Taxes in Europe" for the standard
// rates of VAT of the EU's countries, and writes them as Go code (make tax-rates). With
// -check it only says whether the code still has what the database says.
package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	service = "https://ec.europa.eu/taxation_customs/tedb/ws/"
	action  = "urn:ec.europa.eu:taxud:tedb:services:v1:VatRetrievalService/RetrieveVatRates"
	// from is the first day that the table needs: nothing was sold with Innkeeper before.
	from = "2025-01-01"
)

// countries are the EU's, by their codes in ISO 3166. The database has EL for Greece in
// its answers, and takes both.
var countries = strings.Fields("AT BE BG CY CZ DE DK EE ES FI FR GR HR HU IE IT LT LU LV MT NL PL PT RO SE SI SK")

type answer struct {
	Results []struct {
		State   string `xml:"memberState"`
		Type    string `xml:"type"`
		Kind    string `xml:"rate>type"`
		Value   string `xml:"rate>value"`
		On      string `xml:"situationOn"`
		Comment string `xml:"comment"`
	} `xml:"Body>retrieveVatRatesRespMsg>vatRateResults"`
}

type entry struct {
	country, from string
	rate          int
}

func main() {
	file := flag.String("o", "internal/tax/rates_eu.go", "the file to write")
	check := flag.Bool("check", false, "compare the file with the database, and change nothing")
	flag.Parse()
	if err := run(*file, *check); err != nil {
		fmt.Fprintln(os.Stderr, "tedb:", err)
		os.Exit(1)
	}
}

func run(file string, check bool) error {
	body, err := ask(time.Now().AddDate(1, 0, 0).Format(time.DateOnly))
	if err != nil {
		return err
	}
	entries, err := read(body)
	if err != nil {
		return err
	}
	code, err := write(entries)
	if err != nil {
		return err
	}
	if !check {
		return os.WriteFile(file, code, 0o644) //nolint:gosec // code, for all to read
	}
	have, err := os.ReadFile(file) //nolint:gosec // the caller's
	if err != nil {
		return err
	}
	if !bytes.Equal(have, code) {
		return errors.New("the database says something else by now: run make tax-rates, and look at what changed")
	}
	fmt.Println("The rates of VAT in the EU are those of the Commission's database.")
	return nil
}

// ask returns the database's answer: all rates between two days.
func ask(to string) ([]byte, error) {
	var b strings.Builder
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" xmlns:m="urn:ec.europa.eu:taxud:tedb:services:v1:IVatRetrievalService" xmlns:t="urn:ec.europa.eu:taxud:tedb:services:v1:IVatRetrievalService:types"><s:Body><m:retrieveVatRatesReqMsg><t:memberStates>`)
	for _, c := range countries {
		if c == "GR" {
			c = "EL"
		}
		b.WriteString("<t:isoCode>" + c + "</t:isoCode>")
	}
	b.WriteString("</t:memberStates><t:from>" + from + "</t:from><t:to>" + to + "</t:to></m:retrieveVatRatesReqMsg></s:Body></s:Envelope>")
	req, err := http.NewRequest(http.MethodPost, service, strings.NewReader(b.String())) //nolint:noctx // the client has a limit
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+action+`"`)
	res, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the database answers %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 100<<20))
}

// read finds the standard rates in an answer: for each country, the days on which its rate
// became another one.
func read(body []byte) ([]entry, error) {
	var a answer
	if err := xml.Unmarshal(body, &a); err != nil {
		return nil, err
	}
	all := map[string][]entry{}
	for _, r := range a.Results {
		// The Canary Islands and imports have lines of their own.
		if r.Type != "STANDARD" || r.Kind != "DEFAULT" || strings.HasPrefix(r.Comment, "VAT - ") {
			continue
		}
		if r.State == "EL" {
			r.State = "GR"
		}
		var whole, part int
		if n, err := fmt.Sscanf(r.Value, "%d.%d", &whole, &part); n != 2 || err != nil || part > 9 || len(r.On) < len(from) {
			return nil, fmt.Errorf("%s has the rate %q since %q", r.State, r.Value, r.On)
		}
		all[r.State] = append(all[r.State], entry{r.State, r.On[:len(from)], whole*100 + part*10})
	}
	var out []entry
	for _, c := range countries {
		es := all[c]
		if len(es) == 0 {
			return nil, fmt.Errorf("no rate for %s", c)
		}
		slices.SortFunc(es, func(a, b entry) int { return strings.Compare(a.from, b.from) })
		for i, e := range es {
			if i > 0 && es[i-1].from == e.from && es[i-1].rate != e.rate {
				return nil, fmt.Errorf("%s has two rates from %s on", c, e.from)
			}
			if i == 0 {
				e.from = from
			} else if es[i-1].rate == e.rate {
				continue // said again, as twice a year
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func write(entries []entry) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// SPDX-License-Identifier: AGPL-3.0-only\n\n// Code generated by make tax-rates; DO NOT EDIT.\n\npackage tax\n\n" +
		"// ratesOfTheEU are the standard rates of VAT, from the European Commission's database\n// \"Taxes in Europe\" (https://ec.europa.eu/taxation_customs/tedb/). The first of each country\n// may hold for longer.\nvar ratesOfTheEU = []standing{\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "\t{%q, %q, %d},\n", e.country, e.from, e.rate)
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}
