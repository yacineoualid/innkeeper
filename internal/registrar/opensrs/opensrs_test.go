// SPDX-License-Identifier: AGPL-3.0-only

package opensrs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/opensrs/opensrstest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

var began = time.Date(2027, 1, 10, 23, 30, 0, 0, time.UTC)

func begin(t *testing.T) (*Client, *opensrstest.Server) {
	s := &opensrstest.Server{World: registrartest.New(began)}
	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	return &Client{Username: opensrstest.Username, Key: opensrstest.Key, URL: web.URL, Pause: func(context.Context, time.Duration) error { return nil }}, s
}

func TestScenarios(t *testing.T) {
	registrartest.Scenarios(t, registrartest.Traits{
		Currency: "USD", PerPage: perPage, Register: "SW_REGISTER", Renew: "RENEW", SetNameServers: "ADVANCED_UPDATE_NAMESERVERS", LookUp: "GET",
	}, func(t *testing.T) (registrar.Registrar, *registrartest.World) {
		c, s := begin(t)
		return c, s.World
	})
}

func order(name string) registrar.Order {
	return registrar.Order{Name: name, Holder: registrartest.Ada, NameServers: registrartest.Servers}
}

func TestSign(t *testing.T) {
	// Worked out with md5sum: printf '%s' "$(printf '<a/>key' | md5sum | cut -c1-32)key" | md5sum
	if s := sign([]byte("<a/>"), "key"); s != "732ccdc255adba6f562420d1bd87189d" {
		t.Errorf("the signature is %s", s)
	}
}

func TestEnvelope(t *testing.T) {
	in := assoc{"protocol": "XCP", "a": array{"one", assoc{"two <&> \"'": "3"}, array{}}, "none": "", "deep": assoc{"x": assoc{}}}
	b := encode(in)
	if string(b) != string(encode(in)) {
		t.Error("the same values are not the same bytes")
	}
	out, err := decode(strings.NewReader(string(b)))
	if err != nil || !reflect.DeepEqual(in, out) {
		t.Errorf("%v is %v, %v", in, out, err)
	}

	// Lists are in the order of their keys, and there can be anything between the elements.
	out, err = decode(strings.NewReader(`<?xml version='1.0' encoding="UTF-8" standalone="no" ?>
<!DOCTYPE OPS_envelope SYSTEM "ops.dtd">
<OPS_envelope><header><version>0.9</version></header><body><data_block><dt_assoc>
  <item key="list"><dt_array><item key="10">c</item><item key="2">b</item><item key="0">a</item></dt_array></item>
  <item key="text"> two
      lines </item><item key="empty" />
</dt_assoc></data_block></body></OPS_envelope>`))
	if err != nil || !reflect.DeepEqual(out, assoc{"list": array{"a", "b", "c"}, "text": "two\n      lines", "empty": ""}) {
		t.Errorf("%v, %v", out, err)
	}

	for name, text := range map[string]string{
		"nothing": "", "a page": "<html><body>502</body></html>", "no keys": "<OPS_envelope><body><data_block>words</data_block></body></OPS_envelope>",
		"cut off": string(b[:len(b)-40]), "not known": "<data_block><dt_assoc><item key='a'><b/></item></dt_assoc></data_block>",
		"a bomb":   `<!DOCTYPE a [<!ENTITY x "xxxxxxxxxx">]><data_block><dt_assoc><item key="a">&x;</item></dt_assoc></data_block>`,
		"no place": "<data_block><dt_assoc><item key='a'><dt_array><item key='x'>1</item></dt_array></item></dt_assoc></data_block>",
		"too deep": "<data_block>" + strings.Repeat("<dt_assoc><item key='a'>", 50) + strings.Repeat("</item></dt_assoc>", 50) + "</data_block>",
	} {
		if out, err := decode(strings.NewReader(text)); !errors.Is(err, errEnvelope) {
			t.Errorf("%s: %v, %v", name, out, err)
		}
	}
}

func TestWhoAsks(t *testing.T) {
	c, s := begin(t)
	s.Elsewhere = true
	if _, err := c.Account(t.Context()); !errors.Is(err, registrar.ErrAddress) {
		t.Errorf("from another address: %v", err)
	}
	s.Elsewhere = false
	c.Key = "another"
	if _, err := c.Account(t.Context()); !errors.Is(err, registrar.ErrKey) || strings.Contains(err.Error(), "another") {
		t.Errorf("with another key: %v", err)
	}
	if _, err := c.Check(t.Context(), []string{"a.com", "b.com"}); !errors.Is(err, registrar.ErrKey) {
		t.Errorf("a search with another key: %v", err)
	}
}

// Orders that wait at OpenSRS for somebody to press a button are taken back.
func TestKeptOrders(t *testing.T) {
	c, s := begin(t)
	s.Pending = true
	s.World.Set(func(w *registrartest.World) { w.SetBalance(1) })
	if _, err := c.Register(t.Context(), order("example.com")); !errors.Is(err, registrar.ErrMoney) {
		t.Fatal(err)
	}
	if len(s.Kept) != 0 || s.World.Calls("PROCESS_PENDING") != 1 {
		t.Errorf("they keep %v", s.Kept)
	}
}

func TestWhatOpenSRSDoesNot(t *testing.T) {
	c, s := begin(t)
	s.Strict = true
	if _, err := c.Register(t.Context(), order("example.com")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetKeys(t.Context(), "example.com", []registrar.Key{registrartest.Key}); !errors.Is(err, registrar.ErrCannot) {
		t.Errorf("a key that they do not know: %v", err)
	}
	if err := c.SetKeys(t.Context(), "example.com", nil); err != nil {
		t.Errorf("no key: %v", err)
	}
	all, err := c.Endings(t.Context(), []string{"de"})
	if err != nil || !strings.Contains(all[0].Cannot, "Openprovider") {
		t.Errorf("%+v, %v", all, err)
	}
	// The answer to a change is a success, and what is in it need not be.
	if _, err := c.Register(t.Context(), order("example.de")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetLock(t.Context(), "example.de", true); !errors.Is(err, registrar.ErrCannot) {
		t.Errorf("a lock for .de: %v", err)
	}
	// Whoever has a domain that moves here has to say yes.
	s.World.Set(func(w *registrartest.World) {
		w.Put("other.com", registrartest.Elsewhere{Code: "x", Ends: began.AddDate(0, 5, 0)})
	})
	o := order("other.com")
	o.Code = "x"
	if _, err := c.Move(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	s.World.Set(func(w *registrartest.World) { w.Have("other.com").Waits = registrar.WaitsHolder })
	if d, err := c.Look(t.Context(), "other.com"); err != nil || d.Waits != registrar.WaitsHolder || d.HolderEmail != registrartest.Ada.Email {
		t.Errorf("%+v, %v", d, err)
	}
	s.World.Set(func(w *registrartest.World) {
		d := w.Have("other.com")
		d.State, d.Why = registrar.StateFailed, "Owner declined"
	})
	if d, err := c.Look(t.Context(), "other.com"); err != nil || d.State != registrar.StateFailed || d.Why != "Owner declined" {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestMeaning(t *testing.T) {
	for text, is := range map[string]error{
		"400 Access denied: invalid IP address.": registrar.ErrAddress, "400 Domain already renewed; another renewal cannot be applied": registrar.ErrRenewed, "400 Internal server error.": registrar.ErrLater,
		"465 Domain already renewed": registrar.ErrRenewed, "480 Domain example.com not owned by user.": registrar.ErrGone, "480 Renewals not supported for this TLD.": registrar.ErrCannot,
		"485 Domain taken.": registrar.ErrTaken, "705 Timed out, resubmit request.": registrar.ErrLater, "470 Invalid format of owner contact.": registrar.ErrRefused, "999 What": registrar.ErrRefused,
		"410 Reseller authentication error.": registrar.ErrKey, "440 Registration Failed: over quota.": registrar.ErrMoney, "552 Domain is less than 60 days old.": registrar.ErrStays,
	} {
		code, words, _ := strings.Cut(text, " ")
		if got := meaning(code, words); !errors.Is(got, is) {
			t.Errorf("%s is %v", text, got)
		}
	}
}

func TestNoAnswer(t *testing.T) {
	for name, do := range map[string]http.HandlerFunc{
		"nothing": func(http.ResponseWriter, *http.Request) {}, "a status": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"elsewhere": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		},
	} {
		web := httptest.NewServer(do)
		c := &Client{URL: web.URL, Pause: func(context.Context, time.Duration) error { return nil }}
		if _, err := c.Account(t.Context()); !errors.Is(err, registrar.ErrLater) {
			t.Errorf("%s: %v", name, err)
		}
		web.Close()
	}
}
