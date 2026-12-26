// SPDX-License-Identifier: AGPL-3.0-only

package powerdns

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// madeUp is as much of PowerDNS's API as signing and copying need.
type madeUp struct {
	t     *testing.T
	zones map[string]*madeUpZone
	keys  map[string]string
	asks  []string
	next  int
}

type madeUpZone struct {
	apiZone
	keys  []apiCryptoKey
	meta  map[string][]string
	told  int
	fixed int
}

func newMadeUp(t *testing.T) *madeUp {
	return &madeUp{t: t, zones: map[string]*madeUpZone{}, keys: map[string]string{}}
}

func (m *madeUp) lose() { m.zones, m.keys = map[string]*madeUpZone{}, map[string]string{} }

func (m *madeUp) did() []string { d := m.asks; m.asks = nil; return d }

func (m *madeUp) api(_ context.Context, method, path string, body, into any) error {
	path = strings.TrimPrefix(path, "/api/v1/servers/localhost")
	m.asks = append(m.asks, method+" "+path)
	raw, _ := json.Marshal(body)
	answer := func(v any) error {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, into)
	}
	notFound := &refused{http.StatusNotFound, "Not Found"}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch parts[0] {
	case "cache":
		return nil
	case "tsigkeys":
		var k struct{ Name, Key string }
		_ = json.Unmarshal(raw, &k)
		if len(parts) == 1 {
			m.keys[k.Name] = k.Key
			return nil
		}
		name := strings.TrimSuffix(parts[1], ".")
		if m.keys[name] == "" {
			return notFound
		}
		if method == http.MethodPut {
			m.keys[name] = k.Key
			return nil
		}
		return answer(map[string]string{"key": m.keys[name]})
	}
	var in apiZone
	_ = json.Unmarshal(raw, &in)
	if in.Kind == "Primary" {
		in.Kind = "Master" // as PowerDNS 5.1 does
	}
	hasKeys := func() error {
		for _, k := range in.CopyKeys {
			if m.keys[strings.TrimSuffix(k, ".")] == "" {
				return &refused{http.StatusUnprocessableEntity, fmt.Sprintf("A TSIG key with the name '%s' does not exist", k)}
			}
		}
		return nil
	}
	if method == http.MethodPost && len(parts) == 1 {
		if err := hasKeys(); err != nil {
			return err
		}
		m.zones[in.Name] = &madeUpZone{apiZone: in, meta: map[string][]string{}}
		return nil
	}
	z := m.zones[parts[1]]
	if z == nil {
		return notFound
	}
	if len(parts) == 2 {
		switch method {
		case http.MethodGet:
			out := z.apiZone
			out.DNSSEC = len(z.keys) > 0
			return answer(out)
		case http.MethodPut:
			if err := hasKeys(); err != nil {
				return err
			}
			in.RRSets = z.RRSets
			z.apiZone = in
		case http.MethodPatch:
			for _, r := range in.RRSets {
				z.RRSets = slices.DeleteFunc(z.RRSets, func(h apiRRSet) bool { return h.Name == r.Name && h.Type == r.Type })
				if r.ChangeType == "REPLACE" {
					z.RRSets = append(z.RRSets, r)
				}
			}
		}
		return nil
	}
	switch parts[2] {
	case "notify":
		z.told++
	case "rectify":
		z.fixed++
	case "cryptokeys":
		switch method {
		case http.MethodGet:
			return answer(z.keys)
		case http.MethodDelete:
			z.keys = slices.DeleteFunc(z.keys, func(k apiCryptoKey) bool { return strconv.Itoa(k.ID) == parts[3] })
		case http.MethodPost:
			var k struct{ PrivateKey string }
			_ = json.Unmarshal(raw, &k)
			m.next++
			z.keys = append(z.keys, apiCryptoKey{ID: m.next, Active: true, DNSKEY: "public of " + k.PrivateKey})
		}
	case "metadata":
		var v struct{ Metadata []string }
		_ = json.Unmarshal(raw, &v)
		switch method {
		case http.MethodGet:
			return answer(map[string][]string{"metadata": z.meta[parts[3]]})
		case http.MethodPut:
			z.meta[parts[3]] = v.Metadata
		case http.MethodDelete:
			delete(z.meta, parts[3])
		}
	default:
		m.t.Errorf("asked %s %s", method, path)
	}
	return nil
}

// TestSignedZones: a zone has the key that it should have and no other, the
// others elsewhere may copy it, and all of it comes back once PowerDNS has lost
// its files.
func TestSignedZones(t *testing.T) {
	s, _ := testServer(t, noble)
	api := newMadeUp(t)
	s.API = api.api
	const name = "example.com."
	soa := func(serial int) RRSet {
		return RRSet{name, "SOA", 3600, []string{fmt.Sprintf("ns1.host.example. hostmaster.example.com. %d 10800 3600 1209600 3600", serial)}}
	}
	one := &Key{DNSKEY: "public of one", Private: "one"}
	copies := []Copy{{KeyName: "b", Secret: "s2", Notify: []string{"198.51.100.2"}}, {KeyName: "a", Secret: "s1", Notify: []string{"198.51.100.1", "198.51.100.2"}}}
	apply := func(what string, serial int, k *Key, copies ...Copy) *madeUpZone {
		t.Helper()
		if err := s.ApplyZone(t.Context(), Zone{Name: "example.com", Records: []RRSet{soa(serial)}, Key: k, Copies: copies}); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return api.zones[name]
	}
	onlyLooks := func(what string) {
		t.Helper()
		for _, a := range api.did() {
			if !strings.HasPrefix(a, "GET ") {
				t.Errorf("%s asks %s", what, a)
			}
		}
	}
	check := func(what string, z *madeUpZone, keys, cds string, notify ...string) {
		t.Helper()
		var have []string
		for _, k := range z.keys {
			have = append(have, k.DNSKEY)
		}
		if strings.Join(have, ",") != keys || strings.Join(z.meta["PUBLISH-CDS"], ",") != cds || !slices.Equal(z.meta["ALSO-NOTIFY"], notify) {
			t.Errorf("%s: keys %v, settings %v", what, have, z.meta)
		}
		wantKind, wantEdit := kindNative, ""
		if len(notify) > 0 {
			wantKind = kindPrimary
		}
		if keys != "" {
			wantEdit = "INCREMENT-WEEKS"
		}
		if z.Kind != wantKind || z.SOAEdit != wantEdit || z.APIRectify != (keys != "") {
			t.Errorf("%s: %+v", what, z.apiZone)
		}
	}

	check("a plain one", apply("a plain one", 1, nil), "", "")
	api.did()
	apply("again", 1, nil)
	if d := api.did(); len(d) != 1 {
		t.Errorf("a plain zone as it should be asks %v", d)
	}
	z := apply("signed", 2, one)
	check("signed", z, "public of one", "2")
	if z.fixed != 1 || z.told != 0 {
		t.Errorf("signed: put in order %d times, told %d times", z.fixed, z.told)
	}
	api.did()
	apply("signed again", 2, one)
	onlyLooks("signed again")

	z = apply("copied", 2, one, copies...)
	check("copied", z, "public of one", "2", "198.51.100.1", "198.51.100.2")
	if !slices.Equal(z.CopyKeys, []string{"a.", "b."}) || api.keys["a"] != "s1" || z.told != 1 {
		t.Errorf("copied: %v, keys %v, told %d times", z.CopyKeys, api.keys, z.told)
	}
	api.did()
	apply("copied again", 2, one, copies...)
	onlyLooks("copied again")
	if z = apply("a change", 3, one, copies...); z.told != 2 {
		t.Errorf("a change: told %d times", z.told)
	}

	api.lose()
	z = apply("lost", 3, one, copies...)
	check("lost", z, "public of one", "2", "198.51.100.1", "198.51.100.2")
	if api.keys["b"] != "s2" {
		t.Errorf("lost: keys %v", api.keys)
	}

	check("another key", apply("another key", 4, &Key{DNSKEY: "public of two", Private: "two"}, copies...), "public of two", "2", "198.51.100.1", "198.51.100.2")
	check("leaving", apply("leaving", 5, &Key{DNSKEY: "public of two", Private: "two", Leaving: true}, copies[0]), "public of two", "0", "198.51.100.2")
	z = apply("neither", 6, nil)
	check("neither", z, "", "")
	if len(z.CopyKeys) != 0 {
		t.Errorf("neither: %v may copy it", z.CopyKeys)
	}
}
