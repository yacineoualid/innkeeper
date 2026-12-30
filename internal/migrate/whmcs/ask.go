// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// mostSaid is the longest answer that is read: one client, with their address and notes.
const mostSaid = 1 << 20

// Door is WHMCS's interface for programs, and a key for it that needs nothing but GetClientsDetails for Ask, and GetPayMethods for
// PayMethods.
type Door struct {
	// URL is where WHMCS is, such as https://billing.example.com.
	URL                string
	Identifier, Secret string
	HTTP               *http.Client
}

// Said is what WHMCS says of a client itself.
type Said struct {
	// Owed is what is open of unpaid bills. Whole says that it is written without cents, as some hosts want it.
	Owed   Amount
	Whole  bool
	Credit Amount
	// Gone says that WHMCS does not know the client any more.
	Gone bool
}

// Agrees reports whether WHMCS says the same as its database.
func (s Said) Agrees(owed, credit Amount) bool {
	if s.Gone {
		return false
	}
	if s.Whole {
		owed = owed.part(1, 100) * 100 // as PHP's number_format rounds
	}
	return s.Owed == owed && s.Credit == credit
}

// RefusedError is why WHMCS says nothing, for people: asking again does not help before somebody has done something.
type RefusedError struct{ Why string }

func (r RefusedError) Error() string { return r.Why }

// loose is a value that PHP writes as a text or as a number.
type loose string

func (l *loose) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*l = loose(s)
		return nil
	}
	if len(b) > 0 && (b[0] == '-' || b[0] >= '0' && b[0] <= '9') {
		*l = loose(b)
	}
	return nil // whatever else is there is nothing
}

// Ask asks for one client. All else that WHMCS tells of them is not read.
func (d Door) Ask(ctx context.Context, client int64) (Said, error) {
	status, body, err := d.call(ctx, url.Values{"action": {"GetClientsDetails"}, "clientid": {strconv.FormatInt(client, 10)}, "stats": {"true"}})
	if err != nil {
		return Said{}, err
	}
	return read(client, status, body)
}

func (d Door) call(ctx context.Context, form url.Values) (status int, body []byte, err error) {
	form.Set("responsetype", "json")
	form.Set("identifier", d.Identifier)
	form.Set("secret", d.Secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(d.URL, "/")+"/includes/api.php", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Innkeeper")
	res, err := d.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close() //nolint:errcheck // it was only read
	body, err = io.ReadAll(io.LimitReader(res.Body, mostSaid))
	if err != nil {
		return 0, nil, err
	}
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return 0, nil, fmt.Errorf("it answered with %s", res.Status)
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return 0, nil, RefusedError{"it sends us somewhere else. Write the address at which it is in the end"}
	}
	return res.StatusCode, bytes.TrimPrefix(body, []byte("\ufeff")), nil
}

// PayMethod is a way to pay that WHMCS keeps for a client. Of a card at Stripe, it has the two names by which Stripe knows it. It has
// nothing with which anybody could pay.
type PayMethod struct {
	// Card says that it is one, and Gateway is WHMCS's name for the service where it is kept; empty for WHMCS itself.
	Card    bool
	Gateway string
	// Customer and Method are Stripe's names; empty for another service.
	Customer, Method string
	Last4            string
	Month, Year      int // when a card ends; 0 for not known
}

// PayMethods asks for the ways to pay that WHMCS keeps for a client, in its order. gone says that it does not know the client any more.
func (d Door) PayMethods(ctx context.Context, client int64) (all []PayMethod, gone bool, err error) {
	id := strconv.FormatInt(client, 10)
	status, body, err := d.call(ctx, url.Values{"action": {"GetPayMethods"}, "clientid": {id}})
	if err != nil {
		return nil, false, err
	}
	type said struct {
		Type    string `json:"type"`
		Gateway string `json:"gateway_name"`
		Last4   loose  `json:"card_last_four"`
		Ends    string `json:"expiry_date"`
		Token   string `json:"remote_token"`
	}
	var a struct {
		Result  string          `json:"result"`
		Message string          `json:"message"`
		Client  loose           `json:"clientid"`
		Methods json.RawMessage `json:"paymethods"`
	}
	if err := json.Unmarshal(body, &a); err != nil || a.Result == "" {
		return nil, false, RefusedError{fmt.Sprintf("it does not answer as WHMCS does (HTTP %d). Is this its address?", status)}
	}
	if a.Result != "success" {
		if strings.EqualFold(strings.TrimSpace(a.Message), "Client Not Found") {
			return nil, true, nil
		}
		return nil, false, RefusedError{"WHMCS says: " + words(a.Message)}
	}
	if string(a.Client) != id {
		return nil, false, RefusedError{"it answered about somebody else than was asked for"}
	}
	var list []said
	if err := json.Unmarshal(a.Methods, &list); err != nil {
		return nil, false, RefusedError{"it does not say how its clients pay as its manual has it"}
	}
	for _, x := range list {
		m := PayMethod{Card: strings.HasSuffix(x.Type, "CreditCard"), Gateway: strings.ToLower(strings.TrimSpace(x.Gateway)), Last4: string(x.Last4)}
		m.Month, m.Year = ending(x.Ends)
		var names struct {
			Customer string `json:"customer"`
			Method   string `json:"method"`
		}
		if json.Unmarshal([]byte(html.UnescapeString(x.Token)), &names) == nil {
			m.Customer, m.Method = names.Customer, names.Method
		}
		all = append(all, m)
	}
	return all, false, nil
}

// ending reads when a card ends, such as 02/27.
func ending(s string) (month, year int) {
	m, y, ok := strings.Cut(strings.TrimSpace(s), "/")
	month, err := strconv.Atoi(m)
	year, err2 := strconv.Atoi(y)
	if !ok || err != nil || err2 != nil || month < 1 || month > 12 || year < 0 || year > 9999 {
		return 0, 0
	}
	if year < 100 {
		year += 2000
	}
	return month, year
}

func read(client int64, status int, body []byte) (Said, error) {
	var a struct {
		Result  string `json:"result"`
		Message string `json:"message"`
		Client  struct {
			ID     loose `json:"id"`
			Credit loose `json:"credit"`
		} `json:"client"`
		Stats struct {
			Owed   loose `json:"dueinvoicesbalance"`
			Credit loose `json:"creditbalance"`
		} `json:"stats"`
	}
	var shape *json.UnmarshalTypeError
	if err := json.Unmarshal(body, &a); err != nil && !errors.As(err, &shape) || a.Result == "" {
		return Said{}, RefusedError{fmt.Sprintf("it does not answer as WHMCS does (HTTP %d). Is this its address?", status)}
	}
	if a.Result != "success" {
		if strings.EqualFold(strings.TrimSpace(a.Message), "Client Not Found") {
			return Said{Gone: true}, nil
		}
		return Said{}, RefusedError{"WHMCS says: " + words(a.Message)}
	}
	if string(a.Client.ID) != strconv.FormatInt(client, 10) {
		return Said{}, RefusedError{"it answered about somebody else than was asked for"}
	}
	var s Said
	var ok, whole bool
	if s.Owed, s.Whole, ok = written(string(a.Stats.Owed)); !ok {
		return Said{}, RefusedError{"it does not say what a client owes: " + words(string(a.Stats.Owed))}
	}
	if s.Credit, ok = ParseAmount(string(a.Client.Credit)); !ok {
		if s.Credit, whole, ok = written(string(a.Stats.Credit)); !ok || whole {
			return Said{}, RefusedError{"it does not say what credit a client has: " + words(string(a.Stats.Credit))}
		}
	}
	return s, nil
}

// words makes what somebody else's program says fit for a page.
func words(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(html.UnescapeString(s), ""), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if s == "" {
		return "nothing"
	}
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}

// written reads an amount as WHMCS writes it for people: with the prefix and the suffix of its currency, such as
// $2,645.80 USD, and in one of four forms, one of which has no cents.
func written(s string) (a Amount, whole, ok bool) {
	s = html.UnescapeString(s)
	digit := func(r rune) bool { return r >= '0' && r <= '9' }
	from, to := strings.IndexFunc(s, digit), strings.LastIndexFunc(s, digit)+1
	if from < 0 {
		return 0, false, false
	}
	n, part := s[from:to], ""
	if i := strings.LastIndexAny(n, ".,"); i >= 0 && len(n)-i == 3 {
		n, part = n[:i], n[i+1:]
	}
	if strings.IndexFunc(n, func(r rune) bool { return !digit(r) && !strings.ContainsRune(".,' \u00a0\u202f", r) }) >= 0 {
		return 0, false, false
	}
	groups := strings.FieldsFunc(n, func(r rune) bool { return !digit(r) })
	if last := len(groups) - 1; last > 0 && len(groups[last]) != 3 {
		return 0, false, false // 12.5 is no 125
	}
	n = strings.Join(groups, "")
	if part != "" {
		n += "." + part
	}
	if a, ok = ParseAmount(n); !ok {
		return 0, false, false
	}
	if strings.ContainsRune(s[:from], '-') {
		a = -a
	}
	return a, part == "", true
}
