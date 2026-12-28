// SPDX-License-Identifier: AGPL-3.0-only

// Package opensrstest is a made-up OpenSRS for tests. It takes what the reference says and
// refuses everything else: https://domains.opensrs.guide/docs/overview. It reads and writes
// envelopes in a way of its own, so that a mistake in that of package opensrs is noticed.
package opensrstest

import (
	"crypto/md5" //nolint:gosec // it is their protocol
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// Username and Key are those of the account.
const Username, Key = "adahosting", "0123456789abcdef0123456789abcdef"

// Server is a made-up OpenSRS.
type Server struct {
	World *registrartest.World
	// Elsewhere says that the address from which somebody calls is not allowed.
	Elsewhere bool
	// Strict says that keys of ECDSA are refused, as the reference does not name them.
	Strict bool
	// Pending says that orders for which there is no money are kept, and Kept are those.
	Pending bool
	Kept    []string
}

type (
	node struct {
		Key   string   `xml:"key,attr"`
		Assoc *branch  `xml:"dt_assoc"`
		Array *branch  `xml:"dt_array"`
		Text  string   `xml:",chardata"`
		Other []string `xml:",any"`
	}
	branch struct {
		Items []node `xml:"item"`
	}
	envelope struct {
		XMLName xml.Name `xml:"OPS_envelope"`
		Version string   `xml:"header>version"`
		Block   branch   `xml:"body>data_block>dt_assoc"`
	}
)

func (b *branch) at(key string) *node {
	if b != nil {
		for i := range b.Items {
			if b.Items[i].Key == key {
				return &b.Items[i]
			}
		}
	}
	return &node{}
}

func (b *branch) text(key string) string { return b.at(key).Text }

func (b *branch) list(key string) (all []string) {
	if a := b.at(key).Array; a != nil {
		for i, x := range a.Items {
			if x.Key != strconv.Itoa(i) {
				return nil
			}
			all = append(all, x.Text)
		}
	}
	return all
}

// Values for answers: text, or keys with values, or a list.
type (
	keys map[string]any
	list []any
)

func render(v any) string {
	switch v := v.(type) {
	case keys:
		var b strings.Builder
		b.WriteString("\n<dt_assoc>")
		// Not in the order of the alphabet, as theirs are not, either.
		names := make([]string, 0, len(v))
		for k := range v {
			names = append(names, k)
		}
		slices.SortFunc(names, func(a, b string) int { return strings.Compare(b, a) })
		for _, k := range names {
			fmt.Fprintf(&b, "\n <item key=%q>%s</item>", html.EscapeString(k), render(v[k]))
		}
		return b.String() + "\n</dt_assoc>\n"
	case list:
		var b strings.Builder
		b.WriteString("\n<dt_array>")
		for i := len(v) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "\n <item key='%d'>%s</item>", i, render(v[i]))
		}
		return b.String() + "\n</dt_array>\n"
	case bool:
		return map[bool]string{true: "1", false: "0"}[v]
	default:
		return html.EscapeString(fmt.Sprint(v))
	}
}

// refusal is an error as OpenSRS writes them.
type refusal struct {
	code int
	text string
	with keys
}

func (r refusal) Error() string { return r.text }

type answer struct {
	code int
	text string
	with keys
}

func done(with keys) (answer, error) { return answer{200, "Command Successful", with}, nil }

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	reply := func(a answer, err error) {
		no := refusal{400, "Internal server error.", nil}
		if err != nil {
			if !errors.As(err, &no) {
				no.text += " " + err.Error()
			}
			a = answer(no)
		}
		v := keys{"protocol": "XCP", "object": "DOMAIN", "action": "REPLY", "is_success": err == nil, "response_code": a.code, "response_text": a.text}
		if a.with != nil {
			v["attributes"] = a.with
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = io.WriteString(w, "<?xml version='1.0' encoding=\"UTF-8\" standalone=\"no\" ?>\n<!DOCTYPE OPS_envelope SYSTEM \"ops.dtd\">\n<OPS_envelope>\n<header><version>0.9</version></header>\n<body>\n<data_block>"+render(v)+"</data_block>\n</body>\n</OPS_envelope>\n") //nolint:gosec // XML for tests, and escaped
	}
	hash := func(s string) string { x := md5.Sum([]byte(s)); return hex.EncodeToString(x[:]) } //nolint:gosec // it is their protocol
	switch {
	case r.Method != http.MethodPost || r.URL.Path != "/" || r.Header.Get("Content-Type") != "text/xml":
		w.WriteHeader(http.StatusBadRequest)
		return
	case s.Elsewhere:
		reply(answer{}, refusal{400, "Access denied: invalid IP address", nil})
		return
	case r.Header.Get("X-Username") != Username || r.Header.Get("X-Signature") != hash(hash(string(body)+Key)+Key):
		reply(answer{}, refusal{410, "Reseller authentication error.", nil})
		return
	}
	var e envelope
	if err := xml.Unmarshal(body, &e); err != nil || e.Version != "0.9" || e.Block.text("protocol") != "XCP" || e.Block.text("object") != "DOMAIN" {
		reply(answer{}, refusal{430, fmt.Sprintf("Invalid command. %v", err), nil})
		return
	}
	action := strings.ToUpper(e.Block.text("action"))
	do, ok := map[string]func(registrartest.Call, *branch, string) (answer, error){
		"GET_BALANCE": s.balance, "LOOKUP": s.lookup, "GET_PRICE": s.price, "SW_REGISTER": s.register, "PROCESS_PENDING": s.pending, "RENEW": s.renew, "REDEEM": s.redeem, "REVOKE": s.revoke,
		"GET": s.get, "CHECK_TRANSFER": s.checkTransfer, "GET_REGISTRANT_VERIFICATION_STATUS": s.proof, "SEND_REGISTRANT_VERIFICATION_EMAIL": s.remind,
		"ADVANCED_UPDATE_NAMESERVERS": s.nameServers, "SET_DNSSEC_INFO": s.setKeys, "MODIFY": s.modify, "UPDATE_CONTACTS": s.contacts,
	}[action]
	if !ok {
		reply(answer{}, refusal{430, "Invalid Command: " + action, nil})
		return
	}
	a := e.Block.at("attributes").Assoc
	if a == nil {
		reply(answer{}, refusal{460, "Missing required field.", nil})
		return
	}
	call, ok := s.World.Begin(action)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	out, err := do(call, a, a.text("domain"))
	changes := !slices.Contains([]string{"GET_BALANCE", "LOOKUP", "GET_PRICE", "GET", "CHECK_TRANSFER", "GET_REGISTRANT_VERIFICATION_STATUS"}, action)
	if !call.End(changes && err == nil) {
		panic(http.ErrAbortHandler) // it happened, and nobody hears of it
	}
	reply(out, err)
}

func dollars(n int64) string { return fmt.Sprintf("%d.%02d", n/100, n%100) }

func (s *Server) balance(call registrartest.Call, _ *branch, _ string) (answer, error) {
	return done(keys{"balance": dollars(call.Balance() + 5_00), "hold_balance": "5.00"})
}

func (s *Server) lookup(call registrartest.Call, _ *branch, name string) (answer, error) {
	switch call.Free(name) {
	case registrar.IsTaken:
		return answer{211, "Domain taken", keys{"status": "taken", "email_available": "undef"}}, nil
	case registrar.IsPremium:
		return answer{210, "Domain available", keys{"status": "available", "reason": "Premium Name", "email_available": "undef"}}, nil
	case registrar.IsUnknown:
		return answer{}, refusal{701, "Couldn't extract a TLD or TLD not serviced by OpenSRS", nil}
	}
	return answer{210, "Domain available", keys{"status": "available", "email_available": "undef"}}, nil
}

func (s *Server) price(call registrartest.Call, a *branch, name string) (answer, error) {
	_, ending := registrar.Cut(name)
	p, ok := call.Prices(ending)
	if !ok {
		return answer{}, refusal{701, "Couldn't extract a TLD or TLD not serviced by OpenSRS", nil}
	}
	if a.text("period") != "1" {
		return answer{}, refusal{465, "Invalid data", nil}
	}
	cents, ok := map[string]int64{"new": p.Register, "renewal": p.Renew, "transfer": p.Move}[a.text("reg_type")]
	if !ok {
		return answer{}, refusal{465, "Invalid data", nil}
	}
	return done(keys{"price": dollars(cents)})
}

// said makes an error of the world one of OpenSRS's.
func said(err error) error {
	for _, x := range []struct {
		is   error
		code int
		text string
	}{
		{registrar.ErrTaken, 485, "Domain taken."},
		{registrar.ErrMoney, 440, "Registration Failed: over quota."},
		{registrar.ErrGone, 480, "Domain not owned by user."},
		{registrar.ErrCode, 465, "Invalid data, error= Authorization code is wrong"},
		{registrar.ErrStays, 487, "Domain not transferable."},
		{registrar.ErrPremium, 465, "Registration Failed: premium_price_to_verify is missing"},
		{registrar.ErrCannot, 480, "Redemption is not supported for this domain"},
		{registrar.ErrRefused, 465, "Registration Failed: Invalid data"},
	} {
		if errors.Is(err, x.is) {
			return refusal{x.code, x.text, nil}
		}
	}
	return err
}

var phone = regexp.MustCompile(`^\+[0-9]{1,3}\.[0-9]{4,14}$`)

// holder reads the contacts, of which all have to be there.
// owner is a holder as OpenSRS shows them.
func owner(d *registrartest.Domain) keys {
	h := d.Holder
	country, town, number := registrar.PhoneParts(h.Phone)
	firm := h.Firm
	if firm == "" {
		firm = h.FirstName + " " + h.LastName
	}
	return keys{
		"first_name": h.FirstName, "last_name": h.LastName, "org_name": firm, "address1": h.Street, "address2": "", "address3": "", "city": h.City, "state": h.Region, "postal_code": h.Postcode,
		"country": h.Country, "email": h.Email, "phone": country + "." + town + number + "x12", "fax": "", "status": "active",
	}
}

func holder(set *branch) (h registrar.Holder, lang string, err error) {
	for _, kind := range []string{"owner", "admin", "billing", "tech"} {
		c := set.at(kind).Assoc
		for _, k := range []string{"first_name", "last_name", "org_name", "address1", "city", "country", "postal_code", "phone", "email"} {
			if c.text(k) == "" {
				return h, "", refusal{460, "Missing required field: " + kind + " " + k, nil}
			}
		}
		if !phone.MatchString(c.text("phone")) {
			return h, "", refusal{420, "Invalid telephone number format.", nil}
		}
		if kind != "owner" {
			continue
		}
		lang = c.text("lang")
		h = registrar.Holder{
			FirstName: c.text("first_name"), LastName: c.text("last_name"), Firm: c.text("org_name"), Street: c.text("address1"), Postcode: c.text("postal_code"), City: c.text("city"), Region: c.text("state"),
			Country: c.text("country"), Email: c.text("email"), Phone: c.text("phone"), Answers: map[registrar.Question]string{},
		}
		if h.Firm == h.FirstName+" "+h.LastName {
			h.Firm = ""
		}
	}
	return h, lang, nil
}

func (s *Server) register(call registrartest.Call, a *branch, name string) (answer, error) {
	for _, k := range []string{"reg_username", "reg_password", "custom_nameservers", "custom_tech_contact"} {
		if a.text(k) == "" {
			return answer{}, refusal{460, "Required field '" + k + "' not provided", nil}
		}
	}
	if n := len(a.text("reg_username")); n < 3 || n > 20 {
		return answer{}, refusal{465, "Invalid username", nil}
	}
	if n := len(a.text("reg_password")); n < 10 || n > 20 {
		return answer{}, refusal{465, "Password exceeded maximum length: 20 characters.", nil}
	}
	if a.text("handle") != "process" || a.text("period") != "1" || a.text("auto_renew") != "0" {
		return answer{}, refusal{465, "Invalid data: the order would wait for somebody", nil}
	}
	h, lang, err := holder(a.at("contact_set").Assoc)
	if err != nil {
		return answer{}, err
	}
	_, ending := registrar.Cut(name)
	if nexus := a.at("tld_data").Assoc.at("nexus").Assoc; ending == "us" {
		h.Answers[registrar.AsksUSNexus], h.Answers[registrar.AsksUSPurpose] = nexus.text("category"), nexus.text("app_purpose")
		if h.Answers[registrar.AsksUSNexus] == "" || h.Answers[registrar.AsksUSPurpose] == "" {
			return answer{}, refusal{460, "Missing required field: nexus", nil}
		}
	}
	if (ending == "eu" || ending == "be") && lang == "" {
		return answer{}, refusal{460, "Missing required field: lang", nil}
	}
	var servers []string
	if l := a.at("nameserver_list").Array; l != nil && a.text("custom_nameservers") == "1" {
		for i, x := range l.Items {
			if x.Assoc.text("sortorder") != strconv.Itoa(i+1) {
				return answer{}, refusal{465, "Invalid data: sortorder", nil}
			}
			servers = append(servers, x.Assoc.text("name"))
		}
	}
	if len(servers) < 2 {
		return answer{}, refusal{465, "Invalid data: nameservers", nil}
	}
	var d *registrartest.Domain
	switch a.text("reg_type") {
	case "new":
		d, err = call.Register(name, h, servers)
	case "transfer":
		if a.text("custom_transfer_nameservers") != "1" {
			return answer{}, refusal{465, "Invalid data: the nameservers would stay", nil}
		}
		d, err = call.Move(name, a.text("auth_info"), h, servers)
	default:
		return answer{}, refusal{465, "Invalid data: reg_type", nil}
	}
	if errors.Is(err, registrar.ErrMoney) && s.Pending {
		id := strconv.Itoa(3500000 + len(s.Kept))
		s.Kept = append(s.Kept, id)
		no := refusal{440, "Registration Failed: over quota.", keys{"forced_pending": id, "error": "Insufficient funds"}}
		return answer{}, no
	}
	if err != nil {
		return answer{}, said(err)
	}
	d.Locked = a.text("f_lock_domain") == "1"
	if d.State == registrar.StateMoving && a.text("reg_type") == "new" {
		return answer{250, "Action submitted successfully for processing to asynchronous registry.", keys{"async_reason": "general", "id": d.ID}}, nil
	}
	return answer{200, "Domain registration successfully completed.", keys{"id": d.ID, "registration_code": 200, "registration_text": "Domain registration successfully completed.", "admin_email": h.Email}}, nil
}

func (s *Server) pending(_ registrartest.Call, a *branch, _ string) (answer, error) {
	i := slices.Index(s.Kept, a.text("order_id"))
	if i < 0 || a.text("command") != "cancel" {
		return answer{}, refusal{480, "Order is not a pending or declined order and cannot be processed", nil}
	}
	s.Kept = slices.Delete(s.Kept, i, i+1)
	return done(nil)
}

// owned returns a domain that is in the account, and works.
func owned(call registrartest.Call, name string) (*registrartest.Domain, error) {
	d, err := call.Find(name)
	if err != nil || d.State == registrar.StateMoving || d.State == registrar.StateFailed {
		return nil, said(registrar.ErrGone)
	}
	return d, nil
}

func (s *Server) renew(call registrartest.Call, a *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if a.text("handle") != "process" || a.text("period") != "1" || a.text("auto_renew") != "0" {
		return answer{}, refusal{465, "Invalid data", nil}
	}
	if a.text("currentexpirationyear") != strconv.Itoa(d.Ends.Year()) {
		return answer{}, refusal{541, "Domain's current expiration year in registry doesn't match the year provided by user.", nil}
	}
	again := call.Renew
	if d.State == registrar.StateEnded && call.Early(d) {
		again = call.Restore
	}
	if err := again(d); err != nil {
		return answer{}, said(err)
	}
	return done(keys{"registration expiration date": d.Ends.Format(time.DateTime), "auto_renew": 0, "order_id": 1, "id": d.ID, "admin_email": d.Holder.Email})
}

func (s *Server) redeem(call registrartest.Call, _ *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if d.State == registrar.StateEnded && call.Early(d) {
		return answer{}, refusal{480, "Domain is not in redemption.", nil}
	}
	if err := call.Restore(d); err != nil {
		return answer{}, said(err)
	}
	return done(nil)
}

func (s *Server) revoke(call registrartest.Call, _ *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if err := call.GiveBack(d); err != nil {
		return answer{}, said(err)
	}
	return done(keys{"charge": "0"})
}

func servers(d *registrartest.Domain) list {
	var all list
	for i, n := range d.NameServers {
		all = append(all, keys{"name": strings.ToUpper(n), "sortorder": i + 1})
	}
	return all
}

func (s *Server) get(call registrartest.Call, a *branch, name string) (answer, error) {
	if a.text("type") == "list" {
		return s.list(call, a)
	}
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if d.State == registrar.StateEnded && !call.Early(d) {
		return answer{}, said(registrar.ErrGone)
	}
	switch a.text("type") {
	case "all_info":
		return done(keys{
			"sponsoring_rsp": 1, "expiredate": d.Ends.Format(time.DateTime), "registry_expiredate": d.Ends.Format(time.DateTime), "auto_renew": d.Itself, "let_expire": 0,
			"nameserver_list": servers(d), "registry_createdate": d.Since.Format(time.DateTime), "contact_set": keys{"owner": owner(d)},
		})
	case "owner":
		return done(keys{"contact_set": keys{"owner": owner(d)}})
	case "status":
		return done(keys{"lock_state": d.Locked, "can_modify": 1, "domain_supports": !strings.HasSuffix(name, ".de"), "parkp_status": ""})
	case "domain_auth_info":
		return done(keys{"domain_auth_info": d.Code})
	}
	return answer{}, refusal{460, "Info type not specified.", nil}
}

func (s *Server) list(call registrartest.Call, a *branch) (answer, error) {
	page, _ := strconv.Atoi(a.text("page"))
	limit, _ := strconv.Atoi(a.text("limit"))
	from, err1 := strconv.Atoi(a.text("min_to_expiry"))
	to, err2 := strconv.Atoi(a.text("max_to_expiry"))
	if err1 != nil || err2 != nil || limit < 1 {
		return answer{}, refusal{460, "Missing required field.", nil}
	}
	var names, more list
	for _, d := range call.All() {
		days := int(d.Ends.Sub(call.Now()) / (24 * time.Hour))
		if d.State != registrar.StateActive || days < from || days > to {
			continue
		}
		names = append(names, d.Name)
		more = append(more, keys{d.Name: keys{"expiredate": d.Ends.Format(time.DateTime), "auto_renew": d.Itself, "lock_state": d.Locked, "let_expire": 0, "sponsoring_rsp": 1, "has_whois_privacy": 0}})
	}
	n := len(names)
	low, high := min(page*limit, n), min((page+1)*limit, n)
	return done(keys{"count": n, "remainder": high < n, "domain_list": names[low:high], "ext_results": more[low:high]})
}

func (s *Server) checkTransfer(call registrartest.Call, _ *branch, name string) (answer, error) {
	d, err := call.Find(name)
	switch {
	case err != nil || d.State == registrar.StateEnded:
		return done(keys{"transferrable": 0, "status": "undef", "noservice": 0, "reason": "Domain not registered"})
	case d.State == registrar.StateActive:
		return done(keys{"transferrable": 0, "status": "completed", "reason": "Domain already exists in the account", "noservice": 0})
	case d.State == registrar.StateFailed:
		return done(keys{"transferrable": 0, "status": "cancelled", "reason": d.Why, "noservice": 0})
	}
	status := map[registrar.Waiting]string{registrar.WaitsHolder: "pending_owner", registrar.WaitsRegistry: "pending_registry", registrar.WaitsNobody: "undef"}[d.Waits]
	return done(keys{"transferrable": 0, "status": status, "reason": "Transfer in progress", "request_address": d.Holder.Email, "noservice": 0})
}

func (s *Server) proof(call registrartest.Call, _ *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if _, ending := registrar.Cut(name); len(ending) < 3 {
		return done(keys{"registrant_verification_status": "unverified"})
	}
	p, by := call.Proof(d)
	switch p {
	case registrar.ProofGiven:
		return done(keys{"registrant_verification_status": "verified"})
	case registrar.ProofLate:
		return done(keys{"registrant_verification_status": "suspended", "verification_deadline": by.Format(time.DateTime), "days_to_suspend": -1, "email_bounced": 0})
	}
	return done(keys{"registrant_verification_status": "verifying", "verification_deadline": by.Format(time.DateTime), "days_to_suspend": 5, "email_bounced": 0})
}

func (s *Server) remind(call registrartest.Call, _ *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	d.Reminded++
	return answer{200, "Verification email has been resent successfully.", nil}, nil
}

func (s *Server) nameServers(call registrartest.Call, a *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	all := a.list("assign_ns")
	if a.text("op_type") != "assign" || len(all) < 2 {
		return answer{}, refusal{460, "Missing required field.", nil}
	}
	d.NameServers = all
	return done(nil)
}

func (s *Server) setKeys(call registrartest.Call, a *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	var all []registrar.Key
	if l := a.at("dnssec").Array; l != nil {
		for _, x := range l.Items {
			kind, _ := strconv.Atoi(x.Assoc.text("algorithm"))
			tag, _ := strconv.Atoi(x.Assoc.text("key_tag"))
			if s.Strict && kind == 13 {
				return answer{}, refusal{465, "Invalid data: algorithm", nil}
			}
			if x.Assoc.text("digest_type") != "2" || len(x.Assoc.text("digest")) != 64 {
				return answer{}, refusal{465, "Invalid data: digest", nil}
			}
			all = append(all, registrar.Key{Algorithm: kind, Tag: tag, Digest: x.Assoc.text("digest")})
		}
	}
	d.Keys = all
	return done(nil)
}

func (s *Server) modify(call registrartest.Call, a *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if a.text("affect_domains") != "0" || a.text("data") != "status" {
		return answer{}, refusal{460, "Modify type not specified.", nil}
	}
	details := keys{"response_code": 200, "response_text": "Modification successful"}
	if strings.HasSuffix(name, ".de") {
		details = keys{"response_code": 480, "response_text": "Locking is not supported for this TLD"}
	} else {
		d.Locked = a.text("lock_state") == "1"
	}
	return answer{200, "Modification(s) successful", keys{"details": keys{name: details}}}, nil
}

func (s *Server) contacts(call registrartest.Call, a *branch, name string) (answer, error) {
	d, err := owned(call, name)
	if err != nil {
		return answer{}, err
	}
	if !slices.Contains(a.list("types"), "owner") {
		return answer{}, refusal{460, "Missing required field: types", nil}
	}
	h, _, err := holder(a.at("contact_set").Assoc)
	if err != nil {
		return answer{}, err
	}
	if h.Email != d.Holder.Email {
		d.Proven, d.Asked = time.Time{}, call.Now()
	}
	h.Answers = d.Holder.Answers
	d.Holder = h
	return done(keys{"details": keys{name: keys{"response_code": 200, "response_text": "Contact modification successful"}}})
}
