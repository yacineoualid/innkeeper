// SPDX-License-Identifier: AGPL-3.0-only

// Package ecb reads the rates of exchange that the European Central Bank publishes on each
// working day. The tax offices of the EU take them for the tax on an invoice in another
// currency (article 91 of the VAT Directive), and the One-Stop-Shop wants them.
package ecb

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Service has the rates of the last 90 days.
const Service = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist-90d.xml"

// ErrLater means that the bank does not answer now.
var ErrLater = errors.New("the European Central Bank does not answer now")

// Rate is what one euro is in another currency on a day.
type Rate struct {
	Day      time.Time
	Currency string
	// Millionths is the rate times a million: the bank publishes up to six digits.
	Millionths int64
}

// Client asks the bank.
type Client struct {
	// URL is for tests; empty is Service.
	URL string
	// HTTP asks; nil means one with a limit of its own.
	HTTP *http.Client
}

type file struct {
	Days []struct {
		Day   string `xml:"time,attr"`
		Rates []struct {
			Currency string `xml:"currency,attr"`
			Rate     string `xml:"rate,attr"`
		} `xml:"Cube"`
	} `xml:"Cube>Cube"`
}

// Rates returns those of the last 90 days.
func (c *Client) Rates(ctx context.Context) ([]Rate, error) {
	url, client := c.URL, c.HTTP
	if url == "" {
		url = Service
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Innkeeper")
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", ErrLater, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w (%s)", ErrLater, res.Status)
	}
	var f file
	if err := xml.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&f); err != nil {
		return nil, fmt.Errorf("%w (%w)", ErrLater, err)
	}
	var out []Rate
	for _, d := range f.Days {
		day, err := time.Parse(time.DateOnly, d.Day)
		if err != nil {
			return nil, fmt.Errorf("%w (a day is %.20q)", ErrLater, d.Day)
		}
		for _, r := range d.Rates {
			n, err := millionths(r.Rate)
			if err != nil || len(r.Currency) != 3 {
				return nil, fmt.Errorf("%w (a rate is %.20q)", ErrLater, r.Rate)
			}
			out = append(out, Rate{Day: day, Currency: r.Currency, Millionths: n})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w (its answer has no rates)", ErrLater)
	}
	return out, nil
}

// millionths reads a rate such as "1.1703" without floating point numbers.
func millionths(s string) (int64, error) {
	whole, rest, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 9 || len(rest) > 6 {
		return 0, errors.New("this is no rate")
	}
	var n int64
	for _, c := range whole + rest + strings.Repeat("0", 6-len(rest)) {
		if c < '0' || c > '9' {
			return 0, errors.New("this is no rate")
		}
		n = n*10 + int64(c-'0')
	}
	if n == 0 {
		return 0, errors.New("this is no rate")
	}
	return n, nil
}
