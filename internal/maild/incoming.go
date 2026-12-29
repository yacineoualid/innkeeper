// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bytes"
	"context"
	"net/mail"
	"slices"
	"strconv"
	"strings"
)

// incoming is a message that comes from elsewhere (ADR-0038, decisions 3 to 9).
type incoming struct {
	f       *filter
	client  client
	view    *view
	from    string // the envelope's sender
	to      []string
	headers []header
	text    spool
}

func (m *incoming) sender(address string, _ map[string]string) verdict {
	m.from = address
	return goOn
}

func (m *incoming) recipient(address string) verdict {
	if v := m.alone(address); v.say != sayContinue {
		return v
	}
	m.to = append(m.to, address)
	return goOn
}

func (m *incoming) head(headers []header) verdict {
	m.headers = headers
	if _, err := m.text.Write(headLines(headers)); err != nil {
		return m.unseen(err)
	}
	return goOn
}

// headLines is a message's head as it is on the way, with the empty line at its end.
func headLines(headers []header) []byte {
	var b bytes.Buffer
	for _, h := range headers {
		b.WriteString(h.name + ": " + strings.ReplaceAll(strings.ReplaceAll(h.value, "\r\n", "\n"), "\n", "\r\n") + "\r\n")
	}
	b.WriteString("\r\n")
	return b.Bytes()
}

func (m *incoming) body(chunk []byte) error {
	if _, err := m.text.Write(chunk); err != nil {
		m.unseen(err)
	}
	return nil
}

// unseen lets a message in that cannot be looked at.
func (m *incoming) unseen(err error) verdict {
	m.f.log.Error("a message comes in unlooked at", "error", err)
	m.text.drop()
	m.text.over = true
	return goOn
}

// target is a mailbox here that a message leads to, or an address elsewhere.
type target struct {
	address string
	here    bool
	rule    Rule
	// report says that it comes to a sender of this server's own making: only who
	// got a message from here knows one. That is a report of failure, which often
	// has all the spam in it that it is about.
	report bool
}

// targets says where a message ends up.
func (m *incoming) targets() []target {
	var out []target
	for _, to := range m.to {
		for _, a := range m.view.leads(to) {
			if slices.ContainsFunc(out, func(t target) bool { return t.address == a }) {
				continue
			}
			_, report := m.view.unseal(to)
			t := target{address: a, here: m.view.box(a), report: report}
			if t.here {
				t.rule = m.view.rule(a)
			}
			out = append(out, t)
		}
	}
	return out
}

// rule is how a mailbox wants its mail sorted.
func (v *view) rule(address string) Rule {
	name, domain, _ := split(address)
	if d := v.domains[domain]; d != nil {
		if r, ok := d.Rules[name]; ok {
			return r
		}
	}
	return Rule{Junk: JunkFrom}
}

// author is the address in From, if there is one alone.
func (m *incoming) author() string {
	for _, h := range m.headers {
		if strings.EqualFold(h.name, "From") {
			if is, err := (&mail.AddressParser{WordDecoder: words}).ParseList(unfold(h.value)); err == nil && len(is) == 1 {
				return is[0].Address
			}
			return ""
		}
	}
	return ""
}

func (m *incoming) end(id string) (change, verdict) {
	defer m.text.drop()
	var c change
	if len(m.to) == 1 && m.view.report(m.to[0]) {
		return c, m.read(id)
	}
	// Nobody else writes these.
	seen := map[string]int{}
	for _, h := range m.headers {
		if n := strings.ToLower(h.name); strings.HasPrefix(n, ours) {
			seen[n]++
			c.remove = append(c.remove, place{h.name, seen[n]})
		}
	}
	slices.Reverse(c.remove) // the last first, as the numbers of those after it change
	log, by, led := m.f.log.With("message", id, "from", m.from, "client", m.client.from.Addr().String()), m.client, m.led()
	if led {
		by = m.origin()
		log = log.With("by_way_of_old_server", true, "origin", by.ip())
	}
	author, targets := m.author(), m.targets()
	blocks := func(t target) bool {
		return t.here && (Names(t.rule.Block, author) || Names(t.rule.Block, m.from))
	}
	// What an old server brings goes into Junk then.
	if !led && len(targets) > 0 && !slices.ContainsFunc(targets, func(t target) bool { return !blocks(t) }) {
		log.Info("a message is refused", "why", "the recipient does not want mail from there")
		return c, refuse("550 5.7.1 The recipient does not take mail from this sender")
	}
	if m.text.over || !m.view.Look {
		return c, goOn
	}
	body, err := m.text.read()
	var found finding
	if err == nil {
		found, err = m.f.judge.look(context.Background(), map[string]string{
			"IP": by.ip(), "Hostname": by.name, "Helo": by.helo, "From": m.from,
			"Rcpt": strings.Join(m.to[:min(len(m.to), 1)], ""), "Queue-Id": id, "MTA-Name": m.view.Host,
		}, m.text.size, body)
	}
	if err != nil {
		log.Warn("a message comes in unlooked at", "error", err)
		return c, goOn
	}
	verified := found.verified(author, m.from)
	wants := func(t target) bool {
		return t.here && (t.rule.Junk == 0 || verified && Names(t.rule.Allow, author)) && !blocks(t)
	}
	score, why := found.whole(), found.why()
	switch {
	case slices.ContainsFunc(targets, func(t target) bool { return t.report }) && !found.refuses():
		log.Info("a report of failure comes in", "score", score, "signs", why)
		return c, goOn
	case slices.ContainsFunc(targets, wants):
	case led:
		if found.refuses() || found.program() != "" {
			score = max(score, RefuseFrom) // into Junk, whatever a mailbox calls spam
		}
	case found.program() != "":
		log.Info("a message is refused", "why", "it has a program with it", "kind", found.program(), "score", score, "signs", why)
		return c, refuse("550 5.7.1 Programs (.%s) are not taken as attachments: please send a link to it", found.program())
	case found.refuses():
		log.Info("a message is refused", "why", "it is spam", "score", score, "signs", why)
		return c, refuse("550 5.7.1 This message looks like spam, and was not delivered (%d)", score)
	case score >= JunkFrom && len(targets) > 0 && !slices.ContainsFunc(targets, func(t target) bool { return t.here }):
		log.Info("a message is refused", "why", "spam is not passed on", "score", score, "signs", why)
		return c, refuse("550 5.7.1 This message looks like spam, and is not passed on (%d)", score)
	}
	c.add = append(c.add, header{HeaderSpam, strings.TrimSpace(strconv.Itoa(score) + " " + why)})
	if verified {
		c.add = append(c.add, header{HeaderFrom, FromVerified})
	}
	log.Info("a message comes in", "score", score, "signs", why, "verified", verified)
	return c, goOn
}

func (m *incoming) drop() { m.text.drop() }

// forwarded is a message from elsewhere that goes on to elsewhere, and comes in here
// for a second time (ADR-0037, decision 10). Only Postfix brings it.
type forwarded struct {
	f    *filter
	from string
}

func (m *forwarded) sender(address string, _ map[string]string) verdict {
	m.from = address
	return goOn
}
func (m *forwarded) recipient(string) verdict     { return goOn }
func (m *forwarded) body([]byte) error            { return nil }
func (m *forwarded) end(string) (change, verdict) { return change{}, goOn }
func (m *forwarded) drop()                        {}

// head keeps spam here. Whoever else it is for has it in Junk.
func (m *forwarded) head(headers []header) verdict {
	for _, h := range headers {
		if !strings.EqualFold(h.name, HeaderSpam) {
			continue
		}
		text, _, _ := strings.Cut(strings.TrimSpace(h.value), " ")
		if score, err := strconv.Atoi(text); err == nil && score >= JunkFrom {
			m.f.log.Info("a message is not passed on", "from", m.from, "why", "it looks like spam", "score", score)
			return verdict{say: sayDiscard}
		}
	}
	return letGo // it is not signed: we did not write it
}
