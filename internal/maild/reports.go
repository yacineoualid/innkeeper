// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

// reportsADay is how many reports about a domain are taken in a day. Large providers
// send one each.
const reportsADay = 100

// reports keeps what others report about the domains here (ADR-0038, decision 18).
type reports struct {
	dir   string
	taken *limits
	mu    sync.Mutex // one after the other: they are counted
	now   func() time.Time
}

// report reports whether an address is the one of a domain here to which reports go. A
// mailbox or an address of that name, which nobody can make now, would come first.
func (v *view) report(address string) bool {
	name, domain, ok := split(address)
	d := v.domains[domain]
	return ok && name == mailreport.Name && d != nil && d.Receives && !d.boxes[name] && len(d.forwards[name]) == 0
}

// alone says what is wrong with one more recipient: a report comes in a message of its
// own, as it is not delivered but read.
func (m *incoming) alone(address string) verdict {
	if len(m.to) > 0 && (m.view.report(address) || m.view.report(m.to[0])) {
		return refuse("452 4.5.3 Please send this in a message of its own")
	}
	return goOn
}

// read takes a report in. Whoever sends one has to prove who they are: anybody could
// have the page say anything otherwise.
func (m *incoming) read(id string) verdict {
	f := m.f
	_, about, _ := split(m.to[0])
	log := f.log.With("message", id, "from", m.from, "client", m.client.from.Addr().String(), "domain", about)
	no := func(why string, v verdict) verdict {
		log.Info("a report is refused", "why", why)
		return v
	}
	switch {
	case f.reports == nil || !m.view.Look:
		return no("the filter for spam is off", refuse("550 5.7.1 Reports are not read here now"))
	case m.text.over:
		return no("it is too large", refuse("552 5.3.4 This is too large for a report"))
	case !f.reports.taken.take(about, reportsADay):
		return no("there were too many today", refuse("452 4.2.2 There were too many reports today"))
	}
	body, err := m.text.read()
	var found finding
	if err == nil {
		found, err = f.judge.look(context.Background(), map[string]string{
			"IP": m.client.from.Addr().String(), "Hostname": m.client.name, "Helo": m.client.helo, "From": m.from, "Rcpt": m.to[0], "Queue-Id": id, "MTA-Name": m.view.Host,
		}, m.text.size, body)
	}
	if err != nil {
		log.Warn("a report cannot be looked at", "error", err)
		return tryNow
	}
	author := m.author()
	if !found.verified(author, m.from) {
		return no("it does not prove who sent it", refuse("550 5.7.1 Reports are taken only from senders who prove who they are, by DKIM or SPF"))
	}
	if body, err = m.text.read(); err != nil {
		log.Warn("a report cannot be read", "error", err)
		return tryNow
	}
	_, from, _ := split(author)
	r, err := mailreport.Read(body)
	if err == nil && !strings.EqualFold(r.Domain, about) {
		err = errors.New("it is about " + r.Domain)
	}
	if err != nil {
		return no(err.Error(), refuse("550 5.7.1 This address takes reports about %s only, as DMARC and TLSRPT have them", about))
	}
	r.From = from
	switch err := f.reports.keep(r); {
	case errors.Is(err, mailreport.ErrFull):
		return no("there are too many", refuse("452 4.2.2 There are too many reports"))
	case err != nil:
		log.Warn("a report cannot be kept", "error", err)
		return tryNow
	}
	log.Info("a report is taken in", "by", from, "report", r.ID)
	return verdict{say: sayDiscard} // it is read, and goes no further
}

func (r *reports) keep(one *mailreport.Report) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return mailreport.Save(r.dir, one, r.now())
}
