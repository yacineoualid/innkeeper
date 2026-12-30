// SPDX-License-Identifier: AGPL-3.0-only

package whmcstest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Written is an amount as WHMCS writes it for people, in the form that a host uses in Europe or in America.
func Written(cents int64, code string) string {
	sign, part := "", ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	units := strconv.FormatInt(cents/100, 10)
	for ; len(units) > 3; units = units[:len(units)-3] {
		part = "," + units[len(units)-3:] + part
	}
	s := fmt.Sprintf("%s%s.%02d", units, part, cents%100)
	if code == "EUR" {
		return sign + strings.NewReplacer(".", ",", ",", ".").Replace(s) + " €"
	}
	return sign + "$" + s + " " + code
}

// Interface answers GetClientsDetails as WHMCS's public documentation says, to whoever has the key, and nothing else.
func (h *Host) Interface(identifier, secret string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		say := func(status int, a map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(a)
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		switch {
		case r.URL.Path != "/includes/api.php" || r.Method != http.MethodPost || r.URL.RawQuery != "" || r.PostFormValue("responsetype") != "json":
			http.NotFound(w, r)
			return
		case r.PostFormValue("identifier") != identifier || r.PostFormValue("secret") != secret:
			say(http.StatusForbidden, map[string]any{"result": "error", "message": "Authentication Failed"})
			return
		case r.PostFormValue("action") != "GetClientsDetails":
			say(http.StatusForbidden, map[string]any{"result": "error", "message": "Invalid Permissions"})
			return
		}
		id, err := strconv.Atoi(r.PostFormValue("clientid"))
		if err != nil || id < 1 || id > len(h.Clients) {
			say(http.StatusOK, map[string]any{"result": "error", "message": "Client Not Found"})
			return
		}
		c := &h.Clients[id-1]
		code := h.Currencies[c.Currency-1].Code
		client := map[string]any{
			"client_id": c.ID, "id": c.ID, "firstname": c.First, "lastname": c.Last, "companyname": c.Company, "email": c.Email, "address1": c.Street, "city": c.City, "country": c.Country, "notes": c.Notes,
			"currency_code": code, "status": c.Status, "credit": money(c.Credit), "customfields": []any{}, "users": map[string]any{"user": []any{}},
		}
		out := map[string]any{"result": "success", "client": client}
		if r.PostFormValue("stats") == "true" {
			out["stats"] = map[string]any{"dueinvoicesbalance": Written(h.Owed(c.ID), code), "creditbalance": Written(c.Credit, code), "income": Written(0, code), "isAffiliate": false}
		}
		say(http.StatusOK, out)
	})
}
