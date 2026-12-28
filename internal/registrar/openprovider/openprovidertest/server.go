// SPDX-License-Identifier: AGPL-3.0-only

// Package openprovidertest is a made-up Openprovider for tests. It takes what the reference
// says and refuses everything else, so that a field with a wrong name does not go unnoticed:
// https://developer.openprovider.com/rest-api-documentation.html.
package openprovidertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

const (
	// Username and Password are those with which one can sign in.
	Username, Password = "host@example.com", "a-password"
	// Reseller is the number of the account, and Company whose it is.
	Reseller, Company = 4711, "Ada Hosting GmbH"
	// Offset is how long before the registry's own day a domain has to be renewed.
	Offset = 2 * 24 * time.Hour
)

// Server is a made-up Openprovider.
type Server struct {
	World *registrartest.World
	mux   http.ServeMux
	// tokens are good until some time. The world's lock is held while they are looked at.
	tokens  map[string]time.Time
	handles map[string]*customer
	signIns int
}

// refusal is an error as Openprovider numbers them.
type refusal struct {
	code int
	desc string
}

func (r refusal) Error() string { return r.desc }

type (
	domainName struct {
		Name      string `json:"name"`
		Extension string `json:"extension"`
	}
	nameServer struct {
		Name string `json:"name"`
		IP   string `json:"ip,omitempty"`
		IP6  string `json:"ip6,omitempty"`
		Nr   int    `json:"seq_nr"`
	}
	key struct {
		Flags     int    `json:"flags"`
		Protocol  int    `json:"protocol"`
		Algorithm int    `json:"alg"`
		PublicKey string `json:"pub_key"`
	}
	extra struct {
		Name string            `json:"name"`
		Data map[string]string `json:"data"`
	}
	customer struct {
		Name struct {
			First string `json:"first_name"`
			Last  string `json:"last_name"`
		} `json:"name"`
		Company string `json:"company_name"`
		Email   string `json:"email"`
		Locale  string `json:"locale"`
		Address struct {
			Street  string `json:"street"`
			Number  string `json:"number"`
			Suffix  string `json:"suffix"`
			Zip     string `json:"zipcode"`
			City    string `json:"city"`
			State   string `json:"state"`
			Country string `json:"country"`
		} `json:"address"`
		Phone struct {
			Country    string `json:"country_code"`
			Area       string `json:"area_code"`
			Subscriber string `json:"subscriber_number"`
		} `json:"phone"`
		Extra    []extra `json:"extension_additional_data"`
		Comments string  `json:"comments"`
	}
	order struct {
		Domain      domainName   `json:"domain"`
		Period      int          `json:"period"`
		Autorenew   string       `json:"autorenew"`
		Code        string       `json:"auth_code"`
		Owner       string       `json:"owner_handle"`
		Admin       string       `json:"admin_handle"`
		Tech        string       `json:"tech_handle"`
		Billing     string       `json:"billing_handle"`
		NameServers []nameServer `json:"name_servers"`
	}
	change struct {
		ID          int           `json:"id"`
		Domain      domainName    `json:"domain"`
		Owner       string        `json:"owner_handle"`
		Admin       string        `json:"admin_handle"`
		Tech        string        `json:"tech_handle"`
		Billing     string        `json:"billing_handle"`
		NameServers *[]nameServer `json:"name_servers"`
		Keys        *[]key        `json:"dnssec_keys"`
		Locked      *bool         `json:"is_locked"`
		Autorenew   string        `json:"autorenew"`
	}
	about struct {
		ID     int        `json:"id"`
		Domain domainName `json:"domain"`
		Period int        `json:"period"`
		Kind   string     `json:"auth_code_type"`
	}
)

// New returns one that sells what is in a world.
func New(w *registrartest.World) *Server {
	w.Set(func(w *registrartest.World) { w.EndsBefore(Offset) })
	s := &Server{World: w, tokens: map[string]time.Time{}, handles: map[string]*customer{}}
	s.mux.HandleFunc("POST /v1/auth/login", s.signIn)
	s.on("GET /v1/resellers", false, s.reseller)
	s.on("GET /v1/tlds", false, s.tlds)
	s.on("GET /v1/domains/additional-data", false, s.additional)
	s.on("GET /v1/domains/additional-data/customers", false, s.additionalOfCustomers)
	s.on("POST /v1/domains/check", false, s.check)
	s.on("GET /v1/customers", false, s.customers)
	s.on("POST /v1/customers", true, s.newCustomer)
	s.on("GET /v1/customers/{handle}", false, s.oneCustomer)
	s.on("GET /v1/customers/verifications/emails/domains", false, s.proofs)
	s.on("POST /v1/customers/verifications/emails/restart", true, s.remind)
	s.on("GET /v1/domains", false, s.list)
	s.on("POST /v1/domains", true, s.register)
	s.on("POST /v1/domains/transfer", true, s.move)
	s.on("PUT /v1/domains/{id}", true, s.update)
	s.on("DELETE /v1/domains/{id}", true, s.giveBack)
	s.on("POST /v1/domains/{id}/renew", true, s.renew)
	s.on("POST /v1/domains/{id}/restore", true, s.restore)
	s.on("GET /v1/domains/{id}/authcode", false, s.code)
	s.on("POST /v1/domains/{id}/authcode/reset", true, s.resetCode)
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Forget has all tokens end now.
func (s *Server) Forget() { s.World.Set(func(*registrartest.World) { clear(s.tokens) }) }

// SignIns is how often somebody signed in.
func (s *Server) SignIns() (n int) {
	s.World.Set(func(*registrartest.World) { n = s.signIns })
	return n
}

// Handles is how many holders were made.
func (s *Server) Handles() (n int) {
	s.World.Set(func(*registrartest.World) { n = len(s.handles) })
	return n
}

func send(w http.ResponseWriter, data any, err error) {
	body, status := map[string]any{"code": 0, "desc": "", "data": data}, http.StatusOK
	if err != nil {
		no := refusal{199, "An unknown error has occurred! " + err.Error()}
		errors.As(err, &no)
		// The reference does not say which status comes with an error.
		body, status = map[string]any{"code": no.code, "desc": no.desc, "data": ""}, http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// read reads a body, and refuses fields that the reference does not have.
func read(r *http.Request, to any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(to); err != nil {
		return refusal{80, "Invalid request: " + err.Error()}
	}
	return nil
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	call, ok := s.World.Begin("signIn")
	if !ok {
		panic(http.ErrAbortHandler)
	}
	defer call.End(false)
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IP       string `json:"ip"`
	}
	if err := read(r, &in); err != nil {
		send(w, nil, err)
		return
	}
	if in.Username != Username || in.Password != Password {
		send(w, nil, refusal{196, "Authentication/Authorization Failed"})
		return
	}
	s.signIns++
	token := fmt.Sprintf("token-%d", s.signIns)
	s.tokens[token] = call.Now().Add(48 * time.Hour)
	send(w, map[string]any{"token": token, "reseller_id": Reseller}, nil)
}

func (s *Server) on(pattern string, changes bool, do func(registrartest.Call, *http.Request) (any, error)) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		call, ok := s.World.Begin(pattern)
		if !ok {
			panic(http.ErrAbortHandler)
		}
		var data any
		var err error
		if until, ok := s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]; !ok || !call.Now().Before(until) {
			err = refusal{196, "Authentication/Authorization Failed"}
			changes = false
		} else {
			data, err = do(call, r)
		}
		if !call.End(changes && err == nil) {
			panic(http.ErrAbortHandler) // it happened, and nobody hears of it
		}
		send(w, data, err)
	})
}

// said makes an error of the world one of Openprovider's.
func said(err error) error {
	for _, x := range []struct {
		is   error
		code int
		desc string
	}{
		{registrar.ErrTaken, 311, "The domain you want to register is not free!"},
		{registrar.ErrMoney, 920, "Your balance is insufficient"},
		{registrar.ErrGone, 320, "The domain is not in your account; please transfer it to your account first."},
		{registrar.ErrCode, 318, "The authorization code is incorrect or missing"},
		{registrar.ErrStays, 328, "This domain is locked"},
		{registrar.ErrPremium, 379, "You are about to register the premium domain."},
		{registrar.ErrCannot, 376, "Restore operation is not allowed for this domain"},
		{registrar.ErrRefused, 366, "This is not allowed for the current domain status."},
	} {
		if errors.Is(err, x.is) {
			return refusal{x.code, x.desc}
		}
	}
	return err
}

func cents(n int64) json.Number { return json.Number(fmt.Sprintf("%d.%02d", n/100, n%100)) }

func price(n int64) map[string]any {
	p := map[string]any{"price": cents(n), "currency": "EUR"}
	return map[string]any{"product": p, "reseller": p}
}

func (s *Server) reseller(call registrartest.Call, r *http.Request) (any, error) {
	out := map[string]any{"id": Reseller, "company_name": Company, "balance": cents(call.Balance()), "reserved_balance": 0}
	if r.FormValue("with_settings") == "true" {
		out["settings"] = map[string]any{"currency": "EUR"}
	}
	return out, nil
}

func (s *Server) tlds(call registrartest.Call, r *http.Request) (any, error) {
	results := []any{}
	for _, name := range r.URL.Query()["extensions"] {
		p, ok := call.Prices(name)
		if !ok {
			continue
		}
		one := map[string]any{
			"name": name, "status": "ACT", "min_period": 1, "max_period": 10, "renew_available": true, "transfer_available": true,
			"is_transfer_auth_code_required": true, "dnssec_allowed": true, "dnssec_algorithms": []int{8, 13}, "soft_quarantine_period": p.EarlyDays, "quarantine_period": p.RestoreDays,
		}
		if r.FormValue("with_price") == "true" {
			one["prices"] = map[string]any{
				"create_price": price(p.Register), "renew_price": price(p.Renew), "transfer_price": price(p.Move), "restore_price": price(p.Restore), "soft_restore_price": price(p.RestoreEarly),
			}
		}
		results = append(results, one)
	}
	return map[string]any{"results": results, "total": len(results)}, nil
}

func (s *Server) additional(_ registrartest.Call, _ *http.Request) (any, error) {
	return []any{map[string]any{"name": "idn_script", "description": "Required for domain names containing non-ASCII characters", "required": false, "type": "select"}}, nil
}

func (s *Server) additionalOfCustomers(_ registrartest.Call, r *http.Request) (any, error) {
	field := func(name, description string, required bool) any {
		return map[string]any{"name": name, "description": description, "required": required, "type": "text"}
	}
	switch r.FormValue("domain.extension") {
	case "us":
		return []any{field("nexus_category", "Nexus category", true), field("applicant_purpose", "Applicant purpose", true)}, nil
	case "eu":
		return []any{field("country_of_citizenship", "Country of citizenship", false), field("whois_email", "WHOIS email", false)}, nil
	case "es":
		return []any{field("passport_number", "Passport number. Required in case if domain requester is a private individual", false)}, nil
	}
	return []any{}, nil
}

func (s *Server) check(call registrartest.Call, r *http.Request) (any, error) {
	var in struct {
		Domains []domainName `json:"domains"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if len(in.Domains) > 15 {
		return nil, refusal{701, "Too many domains"}
	}
	results := []any{}
	for _, d := range in.Domains {
		name := d.Name + "." + d.Extension
		one := map[string]any{"domain": name, "status": "active", "is_premium": false}
		switch call.Free(name) {
		case registrar.IsFree:
			one["status"] = "free"
		case registrar.IsPremium:
			one["status"], one["is_premium"] = "free", true
		case registrar.IsUnknown:
			one["status"], one["reason"] = "error", "No such extension"
		}
		results = append(results, one)
	}
	return map[string]any{"results": results}, nil
}

func (s *Server) customers(_ registrartest.Call, r *http.Request) (any, error) {
	results := []any{}
	for handle, c := range s.handles {
		if strings.Contains(c.Comments, r.FormValue("comment_pattern")) {
			results = append(results, map[string]any{"handle": handle, "comments": c.Comments, "is_deleted": false})
		}
	}
	return map[string]any{"results": results, "total": len(results)}, nil
}

// ownerOf is the handle of a domain's holder: that of the order, or one of its own for a domain that
// was there before.
func (s *Server) ownerOf(d *registrartest.Domain) string {
	h := d.Holder
	c := &customer{Company: h.Firm, Email: h.Email, Locale: map[bool]string{true: "de_DE", false: "en_GB"}[h.Language == "de"]}
	c.Name.First, c.Name.Last = h.FirstName, h.LastName
	c.Address.Street, c.Address.Number, c.Address.Suffix = registrar.StreetParts(h.Street)
	c.Address.Zip, c.Address.City, c.Address.State, c.Address.Country = h.Postcode, h.City, h.Region, h.Country
	c.Phone.Country, c.Phone.Area, c.Phone.Subscriber = registrar.PhoneParts(h.Phone)
	handle := fmt.Sprintf("OW%06d-DE", d.ID)
	s.handles[handle] = c
	return handle
}

func (s *Server) oneCustomer(_ registrartest.Call, r *http.Request) (any, error) {
	c := s.handles[r.PathValue("handle")]
	if c == nil {
		return nil, refusal{331, "Invalid owner handle!"}
	}
	return map[string]any{
		"name":         map[string]string{"first_name": c.Name.First, "last_name": c.Name.Last, "full_name": c.Name.First + " " + c.Name.Last, "prefix": "", "initials": ""},
		"company_name": c.Company, "email": c.Email, "locale": c.Locale, "is_deleted": false,
		"address": map[string]string{"street": c.Address.Street, "number": c.Address.Number, "suffix": c.Address.Suffix, "zipcode": c.Address.Zip, "city": c.Address.City, "state": c.Address.State, "country": c.Address.Country},
		"phone":   map[string]string{"country_code": c.Phone.Country, "area_code": c.Phone.Area, "subscriber_number": c.Phone.Subscriber},
	}, nil
}

func (s *Server) newCustomer(_ registrartest.Call, r *http.Request) (any, error) {
	var in customer
	if err := read(r, &in); err != nil {
		return nil, err
	}
	for what, v := range map[string]string{
		"first name": in.Name.First, "last name": in.Name.Last, "street": in.Address.Street, "number": in.Address.Number, "zipcode": in.Address.Zip, "city": in.Address.City,
		"country": in.Address.Country, "email": in.Email, "phone": in.Phone.Subscriber, "area code": in.Phone.Area,
	} {
		if v == "" {
			return nil, refusal{173, "Empty " + what + "!"}
		}
	}
	if !strings.HasPrefix(in.Phone.Country, "+") {
		return nil, refusal{173, "Invalid country code!"}
	}
	handle := fmt.Sprintf("AH%06d-DE", len(s.handles)+1)
	s.handles[handle] = &in
	return map[string]any{"handle": handle}, nil
}

func (s *Server) holder(handle, ending string) (registrar.Holder, error) {
	c := s.handles[handle]
	if c == nil {
		return registrar.Holder{}, refusal{331, "Invalid owner handle!"}
	}
	h := registrar.Holder{
		FirstName: c.Name.First, LastName: c.Name.Last, Firm: c.Company, Street: strings.TrimSpace(c.Address.Street + " " + c.Address.Number + c.Address.Suffix), Postcode: c.Address.Zip, City: c.Address.City,
		Region: c.Address.State, Country: c.Address.Country, Email: c.Email, Phone: c.Phone.Country + " " + c.Phone.Area + " " + c.Phone.Subscriber, Language: c.Locale[:2],
		Answers: map[registrar.Question]string{},
	}
	for _, x := range c.Extra {
		if x.Name != ending {
			continue
		}
		for from, to := range map[string]registrar.Question{
			"nexus_category": registrar.AsksUSNexus, "applicant_purpose": registrar.AsksUSPurpose, "country_of_citizenship": registrar.AsksEUCitizenship,
		} {
			if v := x.Data[from]; v != "" {
				h.Answers[to] = v
			}
		}
	}
	if ending == "us" && len(h.Answers) != 2 {
		return h, refusal{374, "Domain `additionalData` parameter is missing"}
	}
	if ending == "eu" && !registrar.InEU(h.Country) && h.Answers[registrar.AsksEUCitizenship] == "" {
		return h, refusal{175, "Owner is not a citizen of an .EU member-state"}
	}
	return h, nil
}

func hosts(all []nameServer) ([]string, error) {
	var names []string
	for _, n := range all {
		if slices.Contains(names, n.Name) {
			return nil, refusal{222, "Invalid or double nameserver, nameserver must be unique!"}
		}
		names = append(names, n.Name)
	}
	if len(names) < 2 {
		return nil, refusal{221, "You must enter minimum 2 nameserver name and IP address or a groupname!"}
	}
	return names, nil
}

func (s *Server) order(r *http.Request) (order, registrar.Holder, []string, error) {
	var in order
	if err := read(r, &in); err != nil {
		return in, registrar.Holder{}, nil, err
	}
	if in.Period != 1 || in.Autorenew != "off" || in.Admin == "" || in.Tech == "" {
		return in, registrar.Holder{}, nil, refusal{80, "Invalid request"}
	}
	names, err := hosts(in.NameServers)
	if err != nil {
		return in, registrar.Holder{}, nil, err
	}
	h, err := s.holder(in.Owner, in.Domain.Extension)
	return in, h, names, err
}

// when writes a time as Openprovider does: by the clock of Amsterdam.
func when(t time.Time) string {
	if t.IsZero() {
		return "0000-00-00 00:00:00"
	}
	l, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		panic(err)
	}
	return t.In(l).Format(time.DateTime)
}

func state(d *registrartest.Domain) string {
	switch d.State {
	case registrar.StateActive:
		return "ACT"
	case registrar.StateFailed:
		return "FAI"
	case registrar.StateEnded:
		return "DEL"
	}
	return "REQ"
}

func made(d *registrartest.Domain) any {
	return map[string]any{"id": d.ID, "status": state(d), "auth_code": d.Code, "expiration_date": when(d.Ends), "renewal_date": when(d.Ends.Add(-Offset))}
}

func (s *Server) register(call registrartest.Call, r *http.Request) (any, error) {
	in, h, names, err := s.order(r)
	if err != nil {
		return nil, err
	}
	if in.Code != "" {
		return nil, refusal{80, "Invalid request"}
	}
	d, err := call.Register(in.Domain.Name+"."+in.Domain.Extension, h, names)
	if err != nil {
		return nil, said(err)
	}
	return made(d), nil
}

func (s *Server) move(call registrartest.Call, r *http.Request) (any, error) {
	in, h, names, err := s.order(r)
	if err != nil {
		return nil, err
	}
	d, err := call.Move(in.Domain.Name+"."+in.Domain.Extension, in.Code, h, names)
	if errors.Is(err, registrar.ErrRefused) {
		return nil, refusal{313, "The domain you want to transfer is free"}
	}
	if err != nil {
		return nil, said(err)
	}
	return made(d), nil
}

func (s *Server) show(call registrartest.Call, d *registrartest.Domain) any {
	label, ending := registrar.Cut(d.Name)
	servers := []any{}
	for i, n := range d.NameServers {
		servers = append(servers, map[string]any{"name": n, "seq_nr": i + 1, "ip": nil, "ip6": nil})
	}
	out := map[string]any{
		"id": d.ID, "domain": domainName{label, ending}, "status": state(d), "renewal_date": when(d.Ends.Add(-Offset)), "expiration_date": when(d.Ends), "creation_date": when(d.Since), "owner_handle": s.ownerOf(d), "restorable_until": when(time.Time{}),
		"autorenew": map[bool]string{true: "on", false: "off"}[d.Itself], "is_locked": d.Locked, "is_lockable": d.State == registrar.StateActive && !d.NoLock, "is_deleted": d.State == registrar.StateEnded,
		"name_servers": servers, "modify_owner_allowed": ending != "eu", "trade_allowed": ending == "eu", "verification_email_name": d.Holder.Email,
	}
	if d.State == registrar.StateEnded {
		out["restorable_until"] = when(call.RestoreBy(d))
	}
	return out
}

func (s *Server) list(call registrartest.Call, r *http.Request) (any, error) {
	limit, _ := strconv.Atoi(r.FormValue("limit"))
	offset, _ := strconv.Atoi(r.FormValue("offset"))
	if limit < 1 || limit > 1000 {
		return nil, refusal{60, "Search request limit value exceeded"}
	}
	var all []any
	for _, d := range call.All() {
		if name := r.FormValue("full_name"); name != "" && d.Name != name {
			continue
		}
		if (d.State == registrar.StateEnded) != (r.FormValue("is_deleted") == "true") {
			continue
		}
		all = append(all, s.show(call, d))
	}
	total := len(all)
	all = all[min(offset, total):min(offset+limit, total)]
	return map[string]any{"results": append([]any{}, all...), "total": total}, nil
}

// one is the domain that a call is about: its number and its name have to belong together.
func one(call registrartest.Call, r *http.Request, id int, n domainName) (*registrartest.Domain, error) {
	in, _ := strconv.Atoi(r.PathValue("id"))
	d, err := call.ByID(in)
	if err != nil {
		return nil, said(err)
	}
	if id != in || n.Name+"."+n.Extension != d.Name {
		return nil, refusal{80, "Invalid request: another domain"}
	}
	return d, nil
}

func (s *Server) renew(call registrartest.Call, r *http.Request) (any, error) {
	var in about
	if err := read(r, &in); err != nil {
		return nil, err
	}
	d, err := one(call, r, in.ID, in.Domain)
	if err != nil {
		return nil, err
	}
	if in.Period != 1 {
		return nil, refusal{343, "You cannot renew this domain for chosen period"}
	}
	if _, ending := registrar.Cut(d.Name); ending == "de" && d.Ends.Sub(call.Now()) > 28*24*time.Hour {
		return nil, refusal{19307, "This domain can only be renewed within 28 days from its expiration."}
	}
	if err := call.Renew(d); err != nil {
		return nil, said(err)
	}
	return map[string]any{"status": state(d)}, nil
}

func (s *Server) restore(call registrartest.Call, r *http.Request) (any, error) {
	var in about
	if err := read(r, &in); err != nil {
		return nil, err
	}
	d, err := one(call, r, in.ID, in.Domain)
	if err != nil {
		return nil, err
	}
	if err := call.Restore(d); err != nil {
		return nil, said(err)
	}
	return map[string]any{"status": state(d)}, nil
}

func (s *Server) giveBack(call registrartest.Call, r *http.Request) (any, error) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	d, err := one(call, r, id, domainName{r.FormValue("domain.name"), r.FormValue("domain.extension")})
	if err != nil {
		return nil, err
	}
	if err := call.GiveBack(d); err != nil {
		return nil, said(err)
	}
	return map[string]any{"status": state(d)}, nil
}

func (s *Server) update(call registrartest.Call, r *http.Request) (any, error) {
	var in change
	if err := read(r, &in); err != nil {
		return nil, err
	}
	d, err := one(call, r, in.ID, in.Domain)
	if err != nil {
		return nil, err
	}
	if d.State != registrar.StateActive {
		return nil, said(registrar.ErrRefused)
	}
	_, ending := registrar.Cut(d.Name)
	if in.Owner != "" {
		h, err := s.holder(in.Owner, ending)
		if err != nil {
			return nil, err
		}
		if h.Email != d.Holder.Email {
			d.Proven, d.Asked = time.Time{}, call.Now()
		}
		d.Holder = h
	}
	if in.NameServers != nil {
		all, err := hosts(*in.NameServers)
		if err != nil {
			return nil, err
		}
		if n := call.Refused(all...); n != "" {
			return nil, refusal{364, "The name server " + n + " does not answer for this domain."}
		}
		d.NameServers = all
	}
	if in.Keys != nil {
		d.Keys = nil
		for _, k := range *in.Keys {
			if k.PublicKey == "" || k.Protocol != 3 || k.Algorithm != 13 {
				return nil, refusal{896, "DNSSEC processing failed."}
			}
			d.Keys = append(d.Keys, registrar.Key{Flags: k.Flags, Protocol: k.Protocol, Algorithm: k.Algorithm, PublicKey: k.PublicKey})
		}
	}
	if in.Locked != nil {
		d.Locked = *in.Locked
	}
	return map[string]any{"id": d.ID, "status": state(d)}, nil
}

func (s *Server) code(call registrartest.Call, r *http.Request) (any, error) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	d, err := one(call, r, id, domainName{r.FormValue("domain.name"), r.FormValue("domain.extension")})
	if err != nil {
		return nil, err
	}
	if _, ending := registrar.Cut(d.Name); ending == "de" {
		return nil, refusal{319, "Authorization code for this extension cannot be requested"}
	}
	return map[string]any{"auth_code": d.Code, "success": true, "type": "external"}, nil
}

func (s *Server) resetCode(call registrartest.Call, r *http.Request) (any, error) {
	var in about
	if err := read(r, &in); err != nil {
		return nil, err
	}
	d, err := one(call, r, in.ID, in.Domain)
	if err != nil {
		return nil, err
	}
	if d.Locked {
		return nil, refusal{1540, "Cannot request or reset authorization code, domain locked for transfer."}
	}
	d.Code += "-new"
	return map[string]any{"auth_code": d.Code, "success": true, "type": in.Kind}, nil
}

func (s *Server) proofs(call registrartest.Call, r *http.Request) (any, error) {
	results := []any{}
	for _, d := range call.All() {
		_, ending := registrar.Cut(d.Name)
		if d.Name != r.FormValue("domain") || len(ending) < 3 || d.State != registrar.StateActive {
			continue
		}
		p, by := call.Proof(d)
		one := map[string]any{"domain": d.Name, "email": d.Holder.Email, "handle": "AH000001-DE", "status": "in progress", "description": "", "is_suspended": false, "expiration_date": when(by)}
		switch p {
		case registrar.ProofGiven:
			one["status"] = "verified"
		case registrar.ProofLate:
			one["status"], one["description"], one["is_suspended"], one["expiration_date"] = "failed", "expired", true, when(time.Time{})
		}
		results = append(results, one)
	}
	return map[string]any{"results": results, "total": len(results)}, nil
}

func (s *Server) remind(call registrartest.Call, r *http.Request) (any, error) {
	var in struct {
		Email    string `json:"email"`
		Language string `json:"language"`
		Tag      string `json:"tag"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	n := 0
	for _, d := range call.All() {
		if strings.EqualFold(d.Holder.Email, in.Email) {
			d.Reminded++
			d.Asked = call.Now()
			n++
		}
	}
	if n == 0 {
		return nil, refusal{176, "Customer handle not found"}
	}
	return map[string]any{"success": true}, nil
}
