// SPDX-License-Identifier: AGPL-3.0-only

package post

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

// Purpose is what a record of a domain with mail is for.
type Purpose int

// The purposes, in the order in which people read them.
const (
	MX Purpose = iota + 1
	SPF
	DKIM
	DMARC
	IMAP
	Sending
	POP3
	Settings
	TLSReports
	Webmail
)

// Record is a record that a domain with mail needs, with whole names.
type Record struct {
	Purpose Purpose
	Name    string
	Type    string
	Data    string
}

// SettingsHost is the name at which mail programs, and people, find a domain's
// settings. Thunderbird and others look there.
func SettingsHost(domain string) string { return "autoconfig." + domain }

// WebmailHost is the name at which people read a domain's mail in the browser (ADR-0039).
func WebmailHost(domain string) string { return "webmail." + domain }

// Senders are the parts of an SPF record that let a domain's mail go out: the
// server, and what a relay's provider wants.
func Senders(host string, relay []string) []string { return append([]string{"a:" + host}, relay...) }

// Reports is the address to which others send their reports about a domain. ik-mail
// reads them (ADR-0038, decision 18).
func Reports(domain string) string { return mailreport.Name + "@" + domain }

// Records are those that a domain needs whose mail is at a server: host is the
// server's name, relay what the SPF record needs for a relay, selector and key are the
// domain's, as a Key has them, and refuse says that others are asked to refuse what
// only claims to be from the domain. webmail says that the server has webmail.
func Records(domain, host string, relay []string, selector, key string, refuse, webmail bool) []Record {
	policy := "none"
	if refuse {
		policy = "reject"
	}
	out := []Record{
		{MX, domain, "MX", "10 " + host + "."},
		{SPF, domain, "TXT", "v=spf1 " + strings.Join(Senders(host, relay), " ") + " ~all"},
		{DKIM, selector + "._domainkey." + domain, "TXT", key},
		// Without refuse it asks others only for reports, and satisfies those that want
		// one.
		{DMARC, "_dmarc." + domain, "TXT", "v=DMARC1; p=" + policy + "; rua=mailto:" + Reports(domain)},
		{IMAP, "_imaps._tcp." + domain, "SRV", "0 1 993 " + host + "."},
		{Sending, "_submissions._tcp." + domain, "SRV", "0 1 465 " + host + "."},
		{POP3, "_pop3s._tcp." + domain, "SRV", "10 1 995 " + host + "."},
		{Settings, SettingsHost(domain), "CNAME", host + "."},
		{TLSReports, "_smtp._tls." + domain, "TXT", "v=TLSRPTv1; rua=mailto:" + Reports(domain)},
	}
	if webmail {
		out = append(out, Record{Webmail, WebmailHost(domain), "CNAME", host + "."})
	}
	return out
}

// IsSPF and IsDMARC report whether a text is such a record.
func IsSPF(text string) bool { return text == "v=spf1" || strings.HasPrefix(text, "v=spf1 ") }

func IsDMARC(text string) bool {
	version, _, _ := strings.Cut(text, ";")
	return strings.TrimSpace(version) == "v=DMARC1"
}

// IsTLSReports reports whether a text says where reports about encryption go.
func IsTLSReports(text string) bool {
	version, _, _ := strings.Cut(text, ";")
	return strings.TrimSpace(version) == "v=TLSRPTv1"
}

// tag returns what a DMARC record or one like it says for a name.
func tag(record, name string) string {
	for _, t := range strings.Split(record, ";") {
		if k, v, ok := strings.Cut(t, "="); ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Refuses reports whether a DMARC record asks others not to deliver fakes to inboxes.
func Refuses(record string) bool {
	p := strings.ToLower(tag(record, "p"))
	return p == "reject" || p == "quarantine"
}

// ReportsHere reports whether a record has others send their reports to the address
// that is read here.
func ReportsHere(record, domain string) bool {
	for _, a := range strings.Split(tag(record, "rua"), ",") {
		a, _, _ = strings.Cut(strings.TrimSpace(a), "!")
		if strings.EqualFold(a, "mailto:"+Reports(domain)) {
			return true
		}
	}
	return false
}

// HasSenders reports whether an SPF record has all these parts.
func HasSenders(record string, senders []string) bool {
	words := strings.Fields(record)
	return !slices.ContainsFunc(senders, func(s string) bool { return !slices.Contains(words, s) && !slices.Contains(words, "+"+s) })
}

// AddSPF returns an SPF record that lets more servers send.
func AddSPF(record string, senders []string) string {
	words := strings.Fields(record)
	add := slices.DeleteFunc(slices.Clone(senders), func(s string) bool { return HasSenders(record, []string{s}) })
	if len(add) == 0 {
		return record
	}
	// Before what ends it: "all", and "redirect", which comes after everything.
	at := len(words)
	if i := slices.IndexFunc(words, func(w string) bool {
		return strings.TrimLeft(w, "+-~?") == "all" || strings.HasPrefix(w, "redirect=")
	}); i > 0 {
		at = i
	}
	return strings.Join(slices.Insert(words, at, add...), " ")
}

// DNS is what the check of an SPF record asks; *net.Resolver is one.
type DNS interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// errSPF says that a record cannot be used, so that others take it for none.
var errSPF = errors.New("the SPF record is not one that others can use")

// maxAsked is how many questions a record may need (RFC 7208, section 4.6.4).
const maxAsked = 10

// MaySend reports whether a domain's SPF record lets an address send, as others
// see it. Macros, "ptr" and "exists" are taken for a no.
func MaySend(ctx context.Context, dns DNS, domain string, from netip.Addr) (bool, error) {
	asked := 0
	return maySend(ctx, dns, domain, from, &asked)
}

func maySend(ctx context.Context, dns DNS, domain string, from netip.Addr, asked *int) (bool, error) {
	texts, err := dns.LookupTXT(ctx, domain)
	if err != nil && !NotThere(err) {
		return false, err
	}
	texts = slices.DeleteFunc(slices.Clone(texts), func(t string) bool { return !IsSPF(t) })
	if len(texts) != 1 {
		return false, errSPF
	}
	ask := func() error {
		if *asked++; *asked > maxAsked {
			return errSPF
		}
		return nil
	}
	has := func(host, size string) (bool, error) {
		found, err := dns.LookupNetIP(ctx, "ip", host)
		if err != nil && !NotThere(err) {
			return false, err
		}
		return slices.ContainsFunc(found, func(a netip.Addr) bool { return within(a.Unmap(), size, from) }), nil
	}
	redirect := ""
	for _, w := range strings.Fields(texts[0])[1:] {
		if to, ok := strings.CutPrefix(w, "redirect="); ok {
			redirect = to
			continue
		}
		plus := !strings.ContainsAny(w[:1], "-~?")
		name, value, _ := strings.Cut(strings.TrimLeft(w, "+-~?"), ":")
		name, size, _ := strings.Cut(name, "/")
		if value != "" && !strings.HasPrefix(name, "ip") {
			value, size, _ = strings.Cut(value, "/")
		}
		if value == "" {
			value = domain
		}
		hit := false
		switch strings.ToLower(name) {
		case "all":
			hit = true
		case "ip4", "ip6":
			if p, perr := netip.ParsePrefix(value); perr == nil {
				hit = p.Contains(from)
			} else if a, aerr := netip.ParseAddr(value); aerr == nil {
				hit = a == from
			}
		case "a":
			if err := ask(); err != nil {
				return false, err
			}
			if hit, err = has(value, size); err != nil {
				return false, err
			}
		case "mx":
			if err := ask(); err != nil {
				return false, err
			}
			servers, err := dns.LookupMX(ctx, value)
			if err != nil && !NotThere(err) {
				return false, err
			}
			for _, m := range servers {
				if hit, err = has(strings.TrimSuffix(m.Host, "."), size); err != nil {
					return false, err
				} else if hit {
					break
				}
			}
		case "include":
			if err := ask(); err != nil {
				return false, err
			}
			if hit, err = maySend(ctx, dns, value, from, asked); err != nil {
				return false, err
			}
		}
		if hit {
			return plus, nil
		}
	}
	if redirect != "" {
		if err := ask(); err != nil {
			return false, err
		}
		return maySend(ctx, dns, redirect, from, asked)
	}
	return false, nil
}

// within reports whether an address is in the network of another one, such as /24.
func within(a netip.Addr, size string, from netip.Addr) bool {
	if size == "" {
		return a == from
	}
	four, six, _ := strings.Cut(size, "//")
	if a.Is6() {
		four = six
	}
	p, err := netip.ParsePrefix(a.String() + "/" + four)
	return err == nil && p.Contains(from)
}

// NotThere reports whether an error of the DNS says that there is no such record,
// which is an answer.
func NotThere(err error) bool {
	var d *net.DNSError
	return errors.As(err, &d) && d.IsNotFound
}
