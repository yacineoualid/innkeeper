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
	RRSets      []apiRRSet `json:"rrsets"`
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

// ApplyZone makes PowerDNS answer for a zone with these records and no others. A
// zone that has them already is left alone.
func (s *Server) ApplyZone(ctx context.Context, name string, want []RRSet) error {
	id := "/zones/" + dns.Fqdn(name)
	var have apiZone
	err := s.ask(ctx, http.MethodGet, id, nil, &have)
	if isStatus(err, http.StatusNotFound) {
		z := apiZone{Name: dns.Fqdn(name), Kind: "Native", Nameservers: []string{}}
		for _, r := range want {
			z.RRSets = append(z.RRSets, asked(r, ""))
		}
		if err := s.ask(ctx, http.MethodPost, "/zones?rrsets=false", z, nil); err != nil {
			return err
		}
		// PowerDNS remembers for 20 seconds that it had no answer.
		return s.ask(ctx, http.MethodPut, "/cache/flush?domain="+dns.Fqdn(name), nil, nil)
	}
	if err != nil {
		return err
	}
	change := changes(have.RRSets, want)
	if len(change) == 0 {
		return nil
	}
	return s.ask(ctx, http.MethodPatch, id, apiZone{Name: have.Name, RRSets: change}.patch(), nil)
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

// changes are what leads from the records that are there to those that should be.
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
	var out []apiRRSet
	for _, r := range want {
		k := key{r.Name, r.Type}
		if there[k] != normal(r) {
			out = append(out, asked(r, "REPLACE"))
		}
		delete(there, k)
	}
	for _, r := range have {
		if _, left := there[key{r.Name, r.Type}]; left {
			out = append(out, apiRRSet{Name: r.Name, Type: r.Type, ChangeType: "DELETE", Records: []apiRecord{}})
		}
	}
	return out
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
