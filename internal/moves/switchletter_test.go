// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

// madeUpDNS has the records of domains as zone files have them, one on each line, by the
// domain. "a.example NS" has the names of its name servers.
type madeUpDNS map[string]string

func (d madeUpDNS) records(domain string) []zone.Record {
	var out []zone.Record
	for line := range strings.SplitSeq(strings.TrimSpace(d[domain]), "\n") {
		if f := strings.SplitN(strings.TrimSpace(line), " ", 3); len(f) == 3 {
			out = append(out, zone.Record{Name: f[0], Type: f[1], TTL: 3600, Data: f[2]})
		}
	}
	return out
}

func (d madeUpDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	var out []netip.Addr
	for domain := range d {
		for _, r := range d.records(domain) {
			if zone.Full(domain, r.Name) == host && (r.Type == "A" || r.Type == "AAAA") {
				out = append(out, netip.MustParseAddr(r.Data))
			}
		}
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

func (d madeUpDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	var out []*net.MX
	for _, r := range d.records(name) {
		if r.Type == "MX" && r.Name == zone.Top {
			mx := &net.MX{}
			if _, err := fmt.Sscan(r.Data, &mx.Pref, &mx.Host); err != nil {
				return nil, err
			}
			out = append(out, mx)
		}
	}
	return out, nil
}

func (madeUpDNS) LookupTXT(context.Context, string) ([]string, error) { return nil, nil }

func (madeUpDNS) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", nil, errors.New("nobody asks")
}

func (d madeUpDNS) Delegation(_ context.Context, domain string) (zone.Delegation, error) {
	return zone.Delegation{Servers: strings.Fields(d[domain+" NS"])}, nil
}

func (d madeUpDNS) Find(_ context.Context, domain string, _ []string) (zone.Found, error) {
	return zone.Found{Records: d.records(domain)}, nil
}

func (madeUpDNS) Texts(context.Context, string) ([]string, error) { return nil, nil }

func (b *bed) looksAround() {
	b.t.Helper()
	if err := errors.Join(b.s.looks(b.t.Context()), b.s.secondLetters(b.t.Context())); err != nil {
		b.t.Fatal(err)
	}
}

// Whoever has their DNS elsewhere gets a letter that says what to change, and another one if
// nothing happens.
func TestSwitchLetter(t *testing.T) {
	a := busy()
	a.Addons = []string{"second.example"}
	b, s, server, moves := newSwitchBed(t, a)
	sws := switches{b.s}
	b.dns["anna.example NS"], b.dns["second.example NS"] = "ns1.else.example ns2.else.example", "ns1.old.example ns2.old.example"
	b.dns["old.example"] = "ns1 A 192.0.2.7\nns2 A 192.0.2.7"
	b.dns["anna.example"] = "@ A 192.0.2.7\nwww CNAME anna.example.\nshop A 192.0.2.7\nmail A 192.0.2.7\n@ MX 0 mail.anna.example.\n@ TXT v=spf1 ip4:192.0.2.7 ~all\nother A 198.51.100.9\ndefault._domainkey TXT v=DKIM1; p=x"
	b.dns["second.example"] = "@ A 192.0.2.7"
	letter := func() *movesv1.GetLetterResponse {
		t.Helper()
		got, err := sws.GetLetter(b.owner, &movesv1.GetLetterRequest{Id: moves[0]})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := sws.GetLetter(b.owner, &movesv1.GetLetterRequest{Id: moves[0]}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("before the switch: %v", err)
	}
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(time.Minute)
	b.looksAround()
	got := b.sw(moves[0])
	var places []string
	for _, d := range got.GetDomains() {
		places = append(places, strings.ReplaceAll(fmt.Sprintf("%s %s %s %s", d.GetName(), d.GetServers(), d.GetWeb(), d.GetMail()), "DOMAIN_PLACE_", ""))
	}
	if want := []string{"anna.example ELSE OLD OLD", "second.example OLD OLD UNSPECIFIED"}; !slices.Equal(places, want) || !got.GetLetterNeeded() || got.GetLookedAt() == nil {
		t.Fatalf("%q, %v", places, got)
	}
	need := b.server(s, server).GetNeed()
	if !slices.Equal(need.GetUntoldRecords(), moves) || len(need.GetUntoldNameServers()) != 0 {
		t.Errorf("who was not told: %v", need)
	}
	if need.GetAccounts() != 0 || need.GetLed() != 1 || need.GetDomains() != 2 || need.GetOnItsNameServers() != 1 || need.GetLeadingThere() != 2 || need.GetLedAt() != nil {
		t.Errorf("who needs it: %v", need)
	}

	l := letter()
	for _, want := range []string{
		"Blue Host has moved your project anna to a new server.", "The DNS of anna.example is with somebody else",
		"A record of anna.example\n    now:  192.0.2.7\n    then: 203.0.113.5\n", "A record of shop.anna.example\n", "A record of mail.anna.example\n",
		"TXT record of anna.example\n    now:  v=spf1 ip4:192.0.2.7 ~all\n    then: v=spf1 ip4:203.0.113.5 ip4:192.0.2.7 ~all\n",
		"second.example still uses the name servers of the old server. Please ask us", "write to us at help@host.example", "\n\nBlue Host\n",
	} {
		if !strings.Contains(l.GetText(), want) {
			t.Errorf("the letter lacks %q:\n%s", want, l.GetText())
		}
	}
	for _, no := range []string{"198.51.100.9", "www.anna.example", "_domainkey", "%!"} {
		if strings.Contains(l.GetText(), no) {
			t.Errorf("the letter has %q", no)
		}
	}
	if !l.GetNeeded() || l.GetSubject() != "Your project anna has moved: please change your DNS" || l.GetCustomerName() != "" || !strings.Contains(l.GetWhyNot(), "has no customer") {
		t.Errorf("%q, %q, %q", l.GetSubject(), l.GetCustomerName(), l.GetWhyNot())
	}
	send := func(req *movesv1.SendLettersRequest) *movesv1.SendLettersResponse {
		t.Helper()
		req.Ids = moves
		got, err := sws.SendLetters(b.owner, req)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := send(&movesv1.SendLettersRequest{}); len(got.GetIds()) != 0 || len(got.GetHeld()) != 1 || len(b.letters) != 0 {
		t.Errorf("without a customer: %v, %q", got, b.letters)
	}

	// With a customer, who reads German.
	customer := b.text(`WITH o AS (INSERT INTO organizations (name, kind, created_at) VALUES ('Müller', 'customer', now()) RETURNING id) UPDATE hosting_accounts SET customer_id = (SELECT id FROM o) RETURNING customer_id::text`)
	b.language = "de"
	// It says that all of it works here, which is not so as long as the project is suspended.
	b.exec(`UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'x'`)
	if got := send(&movesv1.SendLettersRequest{}); len(got.GetIds()) != 0 || len(got.GetHeld()) != 1 || !strings.Contains(got.GetHeld()[0].GetWhy(), "suspended") || len(b.letters) != 0 {
		t.Errorf("to somebody who is suspended: %v, %q", got, b.letters)
	}
	b.exec(`UPDATE hosting_accounts SET suspended_at = NULL, suspended_for = ''`)
	if l := letter(); l.GetCustomerName() != "Müller" || l.GetWhyNot() != "" || !strings.HasPrefix(l.GetText(), "Blue Host ist mit Ihrem Projekt anna auf einen neuen Server umgezogen.") || !strings.Contains(l.GetText(), "künftig: 203.0.113.5") {
		t.Errorf("%v", l)
	}
	b.noEmails = true
	if got := send(&movesv1.SendLettersRequest{}); len(got.GetHeld()) != 1 || !strings.Contains(got.GetHeld()[0].GetWhy(), "enter a mail relay") {
		t.Errorf("%v", got)
	}
	b.noEmails = false
	for _, bad := range []*movesv1.SendLettersRequest{{Ids: moves, Subject: "x"}, {Ids: moves, Text: "x"}, {Ids: moves, Subject: "a\nBcc: b", Text: "x"}, {Ids: append(slices.Clone(moves), server), Subject: "x", Text: "y"}, {Ids: moves, Subject: "x", Text: strings.Repeat("x", maxLetter+1)}} {
		if _, err := sws.SendLetters(b.owner, bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%.60v: %v", bad, err)
		}
	}
	if got := send(&movesv1.SendLettersRequest{Subject: " Ihr Umzug ", Text: "Liebe Anna,\nbitte 203.0.113.5 eintragen."}); len(got.GetIds()) != 1 || len(b.letters) != 1 || b.letters[0] != customer+"\nIhr Umzug\n\nLiebe Anna,\nbitte 203.0.113.5 eintragen.\n" {
		t.Errorf("%v, %q", got, b.letters)
	}
	if got := b.sw(moves[0]); got.GetLetterAt() == nil || got.GetLetterAgainAt() != nil || got.GetCustomerName() != "Müller" {
		t.Errorf("%v", got)
	}

	if need := b.server(s, server).GetNeed(); len(need.GetUntoldRecords()) != 0 {
		t.Errorf("who was not told: %v", need)
	}

	// Its zone is here: it can have our name servers.
	b.exec(`UPDATE installation SET answers = jsonb_set(answers, '{identity}', COALESCE(answers->'identity', '{}') || '{"nameservers": "NAMESERVERS_OWN", "nameserver_names": ["ns1.host.example"]}')`)
	if l := letter(); !strings.Contains(l.GetText(), "Bitte fragen Sie uns") {
		t.Errorf("without a zone: %s", l.GetText())
	}
	b.exec(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) SELECT id, 'second.example', 1, now(), now() FROM hosting_accounts`)
	if l := letter(); !strings.Contains(l.GetText(), "ein:\n\n    ns1.host.example\n") || strings.Contains(l.GetText(), "Bitte fragen Sie uns") {
		t.Errorf("with one: %s", l.GetText())
	}

	// After a week, only one of the two was done.
	b.dns["anna.example"], b.letters = "@ A 203.0.113.5\nwww CNAME anna.example.\nshop A 203.0.113.5\n@ MX 10 host1.host.example.\n@ TXT v=spf1 ip4:203.0.113.5 ~all\ndefault._domainkey TXT v=DKIM1; p=x", nil
	b.now = b.now.Add(6 * 24 * time.Hour)
	b.looksAround()
	if len(b.letters) != 0 {
		t.Errorf("after six days: %q", b.letters)
	}
	b.now = b.now.Add(2 * 24 * time.Hour)
	b.looksAround()
	if len(b.letters) != 1 || !strings.Contains(b.letters[0], "Ihre DNS-Einträge führen noch zum alten Server") || !strings.Contains(b.letters[0], "Wir haben Ihnen am ") || strings.Contains(b.letters[0], "anna.example liegen") || !strings.Contains(b.letters[0], "second.example benutzt noch die Nameserver") {
		t.Errorf("the second letter: %q", b.letters)
	}
	b.now = b.now.Add(30 * 24 * time.Hour)
	b.looksAround()
	b.looksAround()
	if len(b.letters) != 1 {
		t.Errorf("a third letter: %q", b.letters)
	}

	// All of it leads here: there is nothing to write.
	b.dns["second.example NS"] = "ns1.else.example"
	b.dns["second.example"] = "@ A 203.0.113.5"
	if got, err := sws.LookAgain(b.owner, &movesv1.LookAgainRequest{Ids: moves}); err != nil || len(got.GetIds()) != 1 {
		t.Errorf("%v, %v", got, err)
	}
	b.looksAround()
	if l := letter(); l.GetNeeded() || l.GetText() != "" || b.sw(moves[0]).GetLetterNeeded() {
		t.Errorf("%v", l)
	}
	if got := send(&movesv1.SendLettersRequest{}); len(got.GetHeld()) != 1 || !strings.Contains(got.GetHeld()[0].GetWhy(), "Nothing has to be changed") {
		t.Errorf("%v", got)
	}
}

// Whoever has accounts switched over at night reads in the morning what became of them.
func TestSwitchesOfNight(t *testing.T) {
	var people []cpmovetest.Account
	for _, n := range []string{"anna", "bert", "carl", "dora", "emil"} {
		people = append(people, person(n, n+".example"))
	}
	b, _, server, moves := newSwitchBed(t, people...)
	b.exec(`UPDATE old_servers SET at_once = 1`)
	at := timestamppb.New(b.now.Add(time.Hour))
	b.want(&movesv1.SwitchOverRequest{Ids: moves[:2], NotBefore: at})
	b.now = at.AsTime()
	b.goes(40 * time.Second)
	b.over.says["pause"] = "no Apache"
	b.goes(2 * time.Minute)
	over, failed := 0, 0
	for _, id := range moves[:2] {
		if b.sw(id).GetSwitch().GetHere() {
			over++
		} else {
			failed++
		}
	}
	if len(b.letters) != 1 || !strings.HasPrefix(b.letters[0], b.id.String()+"\n") || !strings.Contains(b.letters[0], "https://panel.host.example/console/moves/from/"+server) {
		t.Fatalf("%q", b.letters)
	}
	if failed == 1 && (!strings.Contains(b.letters[0], "1 account was switched over, and 1 was not") || !strings.Contains(b.letters[0], "- bert: The old site could not be paused. No Apache.")) {
		t.Errorf("%d over: %q", over, b.letters)
	}
	// Three do not work in a row: the letter comes at once, as the others wait.
	b.letters = nil
	b.exec(`UPDATE old_servers SET switches_failed = 1`)
	b.want(&movesv1.SwitchOverRequest{Ids: moves[2:], NotBefore: timestamppb.New(b.now.Add(time.Minute))})
	b.now = b.now.Add(time.Minute)
	b.goes(3 * time.Minute)
	if len(b.letters) != 1 || !strings.Contains(b.letters[0], "0 accounts were switched over, and 2 were not") || !strings.Contains(b.letters[0], "1 other waits for you") {
		t.Errorf("%q", b.letters)
	}
	// One that somebody has switched over now is watched by them. The last one of those before
	// goes on, and with it, these are over.
	b.letters = nil
	delete(b.over.says, "pause")
	b.exec(`UPDATE old_servers SET switches_failed = 0, switches_held = false`)
	b.want(&movesv1.SwitchOverRequest{Ids: moves[2:3]})
	b.goes(2 * time.Minute)
	if !b.sw(moves[2]).GetSwitch().GetHere() || !b.sw(moves[4]).GetSwitch().GetHere() || len(b.letters) != 1 || !strings.Contains(b.letters[0], "1 account was switched over, and 1 was not") || strings.Contains(b.letters[0], "carl") {
		t.Errorf("%q", b.letters)
	}
}

func TestCountWritten(t *testing.T) {
	b, _, _, moves := newSwitchBed(t, busy())
	sws := switches{b.s}
	count := func() (*movesv1.CountWrittenResponse, error) {
		return sws.CountWritten(b.owner, &movesv1.CountWrittenRequest{Id: moves[0]})
	}
	if _, err := count(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("before the switch: %v", err)
	}
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(time.Minute)
	b.over.written = &agentv1.CountWrittenResponse{Files: 3, Examples: []string{"a"}, Databases: []string{"anna_shop"}, Messages: []uint64{0, 4}}
	got, err := count()
	if err != nil || got.GetFiles() != 3 || len(got.GetDatabases()) != 1 || len(got.GetMailboxes()) != 1 || got.GetMailboxes()[0].GetMessages() != 4 || !strings.Contains(got.GetMailboxes()[0].GetAddress(), "@anna.example") || got.GetSince() == nil {
		t.Errorf("%v, %v", got, err)
	}
	b.over.written = nil
	if _, err := count(); err == nil || !strings.Contains(err.Error(), "agent is too old") {
		t.Errorf("%v", err)
	}
}
