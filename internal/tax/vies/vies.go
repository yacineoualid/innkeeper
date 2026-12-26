// SPDX-License-Identifier: AGPL-3.0-only

// Package vies asks the European Commission's service VIES whether a VAT number is good
// (ADR-0046). VIES asks the tax office of the number's country, which is often out for a
// while. So "nobody can say now" is an answer of its own, and never "no".
package vies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Service is where VIES answers.
const Service = "https://ec.europa.eu/taxation_customs/vies/rest-api/check-vat-number"

// ErrLater means that nobody can say now, and that it is worth asking again.
var ErrLater = errors.New("the tax office of that country does not answer now")

// Answer is what the tax office says of a number.
type Answer struct {
	Valid bool
	// Name and Address are empty where the country does not tell them, as Germany.
	Name, Address string
	// Proof is the number of the question, with which one can show later that one asked.
	// Empty if one did not say who asks.
	Proof string
	At    time.Time
}

// Client asks VIES.
type Client struct {
	// URL is for tests; empty is Service.
	URL string
	// HTTP asks; nil means one with a limit of its own.
	HTTP *http.Client
}

type question struct {
	Country   string `json:"countryCode"`
	Number    string `json:"vatNumber"`
	ByCountry string `json:"requesterMemberStateCode,omitempty"`
	ByNumber  string `json:"requesterNumber,omitempty"`
}

type reply struct {
	// Valid is missing when there is no answer, which comes with the status 200, too.
	Valid    *bool     `json:"valid"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Proof    string    `json:"requestIdentifier"`
	At       time.Time `json:"requestDate"`
	Problems []struct {
		Error string `json:"error"`
	} `json:"errorWrappers"`
}

// Check asks about a number. With by, the asker's own number, the answer has a proof.
func (c *Client) Check(ctx context.Context, n tax.Number, by *tax.Number) (Answer, error) {
	q := question{Country: n.Prefix, Number: n.Rest}
	if by != nil {
		q.ByCountry, q.ByNumber = by.Prefix, by.Rest
	}
	r, err := c.ask(ctx, q)
	if err != nil {
		return Answer{}, err
	}
	if r.Valid == nil {
		problem := "no answer"
		if len(r.Problems) > 0 {
			problem = r.Problems[0].Error
		}
		switch problem {
		case "INVALID_REQUESTER_INFO":
			// The asker's own number is not known there. That says nothing of the other one.
			if by != nil {
				return c.Check(ctx, n, nil)
			}
		case "INVALID_INPUT":
			return Answer{At: r.At}, nil // no such number can be
		}
		return Answer{}, fmt.Errorf("%w (%.60s)", ErrLater, problem)
	}
	return Answer{Valid: *r.Valid, Name: known(r.Name), Address: known(r.Address), Proof: known(r.Proof), At: r.At}, nil
}

func (c *Client) ask(ctx context.Context, q question) (reply, error) {
	body, err := json.Marshal(q)
	if err != nil {
		return reply{}, err
	}
	url, client := c.URL, c.HTTP
	if url == "" {
		url = Service
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Innkeeper")
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return reply{}, ctx.Err()
		}
		return reply{}, fmt.Errorf("%w (%w)", ErrLater, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var r reply
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err != nil || res.StatusCode != http.StatusOK && len(r.Problems) == 0 {
		return reply{}, fmt.Errorf("%w (%s)", ErrLater, res.Status)
	}
	return r, nil
}

// known is a text of an answer, which has "---" for what the country does not tell. Some
// have line breaks in addresses, and lots of spaces.
func known(text string) string {
	if strings.Trim(text, "- \n") == "" {
		return ""
	}
	var lines []string
	for l := range strings.Lines(text) {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	text = strings.Join(lines, "\n")
	if r := []rune(text); len(r) > 500 {
		text = string(r[:500])
	}
	return strings.ToValidUTF8(text, "")
}
