// SPDX-License-Identifier: AGPL-3.0-only

package powerdns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// RRSet are all records of one name and type.
type RRSet struct {
	Name     string // whole, with a dot at its end
	Type     string
	TTL      uint32
	Contents []string // as in a zone file, with whole names
}

// Zone is a domain that PowerDNS answers for.
type Zone struct {
	Name    string // without a dot at its end
	Records []RRSet
	// Key signs it (DNSSEC); nil for no signatures.
	Key *Key
	// Copies are name servers elsewhere that copy it.
	Copies []Copy
}

// Key is a zone's key.
type Key struct {
	DNSKEY  string // the record's data
	Private string // as BIND writes private keys
	// Leaving tells registries that look for keys that this one is to go.
	Leaving bool
}

// Copy is a name server elsewhere that copies zones, with a key for
// HMAC-SHA-256.
type Copy struct {
	KeyName, Secret string
	// Notify are its addresses, which hear of changes.
	Notify []string
}

type apiRecord struct {
	Content  string `json:"content"`
	Disabled bool   `json:"disabled"`
}

type apiRRSet struct {
	Name       string      `json:"name"`
	Type       string      `json:"type"`
	TTL        uint32      `json:"ttl"`
	ChangeType string      `json:"changetype,omitempty"`
	Records    []apiRecord `json:"records"`
}

type apiZone struct {
	Name        string     `json:"name"`
	Kind        string     `json:"kind,omitempty"`
	Nameservers []string   `json:"nameservers"`
	SOAEdit     string     `json:"soa_edit"`
	SOAEditAPI  string     `json:"soa_edit_api"`
	APIRectify  bool       `json:"api_rectify"`
	CopyKeys    []string   `json:"master_tsig_key_ids"`
	DNSSEC      bool       `json:"dnssec,omitempty"`
	RRSets      []apiRRSet `json:"rrsets,omitempty"`
}

type apiCryptoKey struct {
	ID     int    `json:"id"`
	Active bool   `json:"active"`
	DNSKEY string `json:"dnskey"`
}

// refused is what PowerDNS says when it does not do something.
type refused struct {
	status int
	text   string
}

func (e *refused) Error() string { return "PowerDNS: " + e.text }

func isStatus(err error, status int) bool {
	var r *refused
	return errors.As(err, &r) && r.status == status
}

const (
	kindNative = "Native"
	// One that others copy, and hear of. PowerDNS takes "Primary" as well, but
	// answers with the old word.
	kindPrimary = "Master"
	// alsoNotify and the others are PowerDNS's settings of single zones.
	alsoNotify, publishCDS, publishCDNSKEY = "ALSO-NOTIFY", "PUBLISH-CDS", "PUBLISH-CDNSKEY"
)

// ApplyZone makes PowerDNS answer for a zone with these records and no others,
// signed or not, and lets others copy it. A zone that is so already is left
// alone.
func (s *Server) ApplyZone(ctx context.Context, z Zone) error {
	want := apiZone{Name: dns.Fqdn(z.Name), Kind: kindNative, Nameservers: []string{}, APIRectify: z.Key != nil, CopyKeys: []string{}}
	for _, c := range z.Copies {
		want.Kind = kindPrimary
		want.CopyKeys = append(want.CopyKeys, dns.Fqdn(c.KeyName))
	}
	slices.Sort(want.CopyKeys)
	if z.Key != nil {
		// PowerDNS makes new signatures each week. The number of the version has to
		// grow with them, or copies elsewhere would keep the old ones until they are
		// over.
		want.SOAEdit = "INCREMENT-WEEKS"
	}
	id := "/zones/" + want.Name
	var have apiZone
	changed := false
	err := s.ask(ctx, http.MethodGet, id, nil, &have)
	missing := isStatus(err, http.StatusNotFound)
	if err != nil && !missing {
		return err
	}
	if missing {
		// It is new, or PowerDNS has lost its files, and the keys with them.
		s.keys.Clear()
	}
	if err := s.copyKeys(ctx, z.Copies); err != nil {
		return err
	}
	if missing {
		for _, r := range z.Records {
			want.RRSets = append(want.RRSets, asked(r, ""))
		}
		if err := s.ask(ctx, http.MethodPost, "/zones?rrsets=false", want, nil); err != nil {
			return err
		}
		// PowerDNS remembers for 20 seconds that it had no answer.
		if err := s.ask(ctx, http.MethodPut, "/cache/flush?domain="+want.Name, nil, nil); err != nil {
			return err
		}
		have, changed = apiZone{Kind: kindNative}, true
	} else {
		slices.Sort(have.CopyKeys)
		if have.Kind != want.Kind || have.SOAEdit != want.SOAEdit || have.APIRectify != want.APIRectify || !slices.Equal(have.CopyKeys, want.CopyKeys) {
			if err := s.ask(ctx, http.MethodPut, id, want, nil); err != nil {
				return err
			}
			changed = true
		}
		if change := changes(have.RRSets, z.Records); len(change) > 0 {
			if err := s.ask(ctx, http.MethodPatch, id, apiZone{RRSets: change}.patch(), nil); err != nil {
				return err
			}
			changed = true
		}
	}
	signed, err := s.applyKey(ctx, id, z.Key, have.DNSSEC)
	if err != nil {
		return err
	}
	if len(z.Copies) > 0 || have.Kind != kindNative {
		var notify []string
		for _, c := range z.Copies {
			notify = append(notify, c.Notify...)
		}
		slices.Sort(notify)
		if err := s.setting(ctx, id, alsoNotify, slices.Compact(notify)...); err != nil {
			return err
		}
	}
	if len(z.Copies) > 0 && (changed || signed) {
		// By itself, it tells them within a minute.
		return s.ask(ctx, http.MethodPut, id+"/notify", nil, nil)
	}
	return nil
}

// copyKeys makes sure that PowerDNS has the keys of those who copy zones.
func (s *Server) copyKeys(ctx context.Context, copies []Copy) error {
	for _, c := range copies {
		if had, ok := s.keys.Load(c.KeyName); ok && had == c.Secret {
			continue
		}
		k := map[string]string{"name": c.KeyName, "algorithm": "hmac-sha256", "key": c.Secret}
		var have struct {
			Key string `json:"key"`
		}
		err := s.ask(ctx, http.MethodGet, "/tsigkeys/"+dns.Fqdn(c.KeyName), nil, &have)
		switch {
		case isStatus(err, http.StatusNotFound):
			err = s.ask(ctx, http.MethodPost, "/tsigkeys", k, nil)
		case err == nil && have.Key != c.Secret:
			err = s.ask(ctx, http.MethodPut, "/tsigkeys/"+dns.Fqdn(c.KeyName), k, nil)
		}
		if err != nil {
			return err
		}
		s.keys.Store(c.KeyName, c.Secret)
	}
	return nil
}

// applyKey makes a zone signed with a key and no other, or not signed. signed is
// whether PowerDNS signs it now. It reports whether anything changed.
func (s *Server) applyKey(ctx context.Context, id string, key *Key, signed bool) (bool, error) {
	if key == nil && !signed {
		return false, nil
	}
	var have []apiCryptoKey
	if err := s.ask(ctx, http.MethodGet, id+"/cryptokeys", nil, &have); err != nil {
		return false, err
	}
	there, changed := false, false
	for _, k := range have {
		if key != nil && !there && k.Active && k.DNSKEY == key.DNSKEY {
			there = true
			continue
		}
		if err := s.ask(ctx, http.MethodDelete, fmt.Sprintf("%s/cryptokeys/%d", id, k.ID), nil, nil); err != nil {
			return false, err
		}
		changed = true
	}
	if key == nil {
		for _, kind := range []string{publishCDS, publishCDNSKEY} {
			if err := s.setting(ctx, id, kind); err != nil {
				return false, err
			}
		}
		return changed, nil
	}
	if !there {
		if err := s.ask(ctx, http.MethodPost, id+"/cryptokeys", map[string]any{"keytype": "csk", "active": true, "published": true, "privatekey": key.Private}, nil); err != nil {
			return false, err
		}
		changed = true
	}
	// Registries that look for keys themselves find this one, or that it is to go
	// (RFC 7344 and 8078).
	cds, cdnskey := "2", "1"
	if key.Leaving {
		cds, cdnskey = "0", "0"
	}
	if err := s.setting(ctx, id, publishCDS, cds); err != nil {
		return false, err
	}
	if err := s.setting(ctx, id, publishCDNSKEY, cdnskey); err != nil {
		return false, err
	}
	if changed {
		return true, s.ask(ctx, http.MethodPut, id+"/rectify", nil, nil)
	}
	return false, nil
}

// setting makes a setting of a zone what it should be; without a value, there is
// none.
func (s *Server) setting(ctx context.Context, id, kind string, values ...string) error {
	path := id + "/metadata/" + kind
	var have struct {
		Metadata []string `json:"metadata"`
	}
	if err := s.ask(ctx, http.MethodGet, path, nil, &have); err != nil && !isStatus(err, http.StatusNotFound) {
		return err
	}
	slices.Sort(have.Metadata)
	switch {
	case slices.Equal(have.Metadata, values):
		return nil
	case len(values) == 0:
		return s.ask(ctx, http.MethodDelete, path, nil, nil)
	}
	return s.ask(ctx, http.MethodPut, path, map[string]any{"kind": kind, "metadata": values}, nil)
}

// patch is the body of a change: PowerDNS takes nothing else in it.
func (z apiZone) patch() any {
	return struct {
		RRSets []apiRRSet `json:"rrsets"`
	}{z.RRSets}
}

func asked(r RRSet, change string) apiRRSet {
	out := apiRRSet{Name: r.Name, Type: r.Type, TTL: r.TTL, ChangeType: change, Records: []apiRecord{}}
	for _, c := range r.Contents {
		out.Records = append(out.Records, apiRecord{Content: written(r, c)})
	}
	return out
}

// written is a record's content as PowerDNS wants it. It takes HTTPS and SVCB
// records only if their parameters are as it would write them itself: in the
// order of their numbers, with quotes only where it uses them.
func written(r RRSet, content string) string {
	if r.Type != "HTTPS" && r.Type != "SVCB" {
		return content
	}
	rr, err := dns.NewRR(fmt.Sprintf("%s %d IN %s %s", r.Name, r.TTL, r.Type, content))
	if err != nil {
		return content
	}
	var b dns.SVCB
	switch v := rr.(type) {
	case *dns.HTTPS:
		b = v.SVCB
	case *dns.SVCB:
		b = *v
	}
	slices.SortFunc(b.Value, func(a, b dns.SVCBKeyValue) int { return int(a.Key()) - int(b.Key()) })
	out := fmt.Sprintf("%d %s", b.Priority, b.Target)
	for _, v := range b.Value {
		switch v.Key() {
		case dns.SVCB_NO_DEFAULT_ALPN, dns.SVCB_OHTTP:
			out += " " + v.Key().String()
		case dns.SVCB_MANDATORY, dns.SVCB_ALPN, dns.SVCB_PORT, dns.SVCB_IPV4HINT, dns.SVCB_IPV6HINT:
			out += " " + v.Key().String() + "=" + v.String()
		default:
			out += " " + v.Key().String() + `="` + v.String() + `"`
		}
	}
	return out
}

// changes are what leads from the records that are there to those that should be. What goes comes
// first: PowerDNS makes one change after another, and takes no address at a name that still is an
// alias, or an alias at one that still has an address.
func changes(have []apiRRSet, want []RRSet) []apiRRSet {
	type key struct{ name, typ string }
	there := map[key]string{}
	for _, r := range have {
		var contents []string
		for _, c := range r.Records {
			contents = append(contents, c.Content)
		}
		there[key{r.Name, r.Type}] = normal(RRSet{r.Name, r.Type, r.TTL, contents})
	}
	var gone, out []apiRRSet
	for _, r := range want {
		k := key{r.Name, r.Type}
		if there[k] != normal(r) {
			out = append(out, asked(r, "REPLACE"))
		}
		delete(there, k)
	}
	for _, r := range have {
		if _, left := there[key{r.Name, r.Type}]; left {
			gone = append(gone, apiRRSet{Name: r.Name, Type: r.Type, ChangeType: "DELETE", Records: []apiRecord{}})
		}
	}
	return append(gone, out...)
}

// normal writes records in one way, whoever wrote them: PowerDNS writes some in
// its own.
func normal(r RRSet) string {
	contents := slices.Clone(r.Contents)
	for i, c := range contents {
		c = written(r, c)
		contents[i] = c
		if rr, err := dns.NewRR(fmt.Sprintf("%s %d IN %s %s", r.Name, r.TTL, r.Type, c)); err == nil && rr != nil {
			contents[i] = strings.TrimPrefix(rr.String(), rr.Header().String())
		}
		if r.Type == "TLSA" || r.Type == "SSHFP" {
			contents[i] = strings.ToLower(contents[i]) // hexadecimal numbers
		}
	}
	slices.Sort(contents)
	return fmt.Sprint(r.TTL, " ", strings.Join(contents, "\n"))
}

// DeleteZone makes PowerDNS answer for a zone no longer.
func (s *Server) DeleteZone(ctx context.Context, name string) error {
	err := s.ask(ctx, http.MethodDelete, "/zones/"+dns.Fqdn(name), nil, nil)
	if isStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// Zones returns the names of the zones that PowerDNS has, without dots at their
// end.
func (s *Server) Zones(ctx context.Context) (map[string]bool, error) {
	var list []struct {
		Name string `json:"name"`
	}
	if err := s.ask(ctx, http.MethodGet, "/zones?dnssec=false", nil, &list); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, z := range list {
		out[strings.TrimSuffix(z.Name, ".")] = true
	}
	return out, nil
}

// ask sends PowerDNS a request about this server's zones. If nobody answers, the
// next Ensure looks at everything again.
func (s *Server) ask(ctx context.Context, method, path string, body, into any) error {
	api := s.API
	if api == nil {
		api = s.overSocket
	}
	err := api(ctx, method, "/api/v1/servers/localhost"+path, body, into)
	var r *refused
	if err != nil && !errors.As(err, &r) {
		s.ready.Store(false)
		s.keys.Clear()
	}
	return err
}

const (
	askTimeout = 30 * time.Second
	maxAnswer  = 64 << 20
)

func (s *Server) overSocket(ctx context.Context, method, path string, body, into any) error {
	lay, err := layoutOf(s.OS)
	if err != nil {
		return err
	}
	key, err := s.key(lay.confFile)
	if err != nil {
		return err
	}
	var send io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		send = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://pdns"+path, send)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", s.path(socket))
		},
	}}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("PowerDNS does not run")
		}
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var said struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &said) != nil || said.Error == "" {
			said.Error = res.Status
		}
		return &refused{res.StatusCode, said.Error}
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(b, into)
}
