// SPDX-License-Identifier: AGPL-3.0-only

// Package maild is ik-mail, the part of a mail server that is Innkeeper's own
// (ADR-0037): it tells Postfix which domains and addresses there are and where
// they lead, sees who sends, turns round what is sent in a stranger's name, and
// signs what goes out. All that it knows is in one file, which the agent writes.
package maild

import (
	"crypto"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// World is what ik-mail knows.
type World struct {
	// Host is the server's name, where all domains' mail goes to.
	Host string `json:"host"`
	// Contact gets what is written to the server itself, such as
	// postmaster@host; empty for nobody.
	Contact string `json:"contact,omitempty"`
	// Seal is the secret with which the senders of forwarded mail are made.
	Seal []byte `json:"seal"`
	// Projects whose programs may send from this server.
	Projects []Project `json:"projects"`
	Domains  []Domain  `json:"domains"`
	// Look says that Rspamd looks at what comes in, and at what goes out.
	Look bool `json:"look,omitempty"`
	// Stopped are the mailboxes, by their addresses, and the projects, by their
	// names, that cannot send for now.
	Stopped []string `json:"stopped,omitempty"`
}

// Project may send with its programs, which run as its user.
type Project struct {
	Name string `json:"name"`
	UID  uint32 `json:"uid"`
	// Hourly is to how many recipients an hour its programs can write, and as many
	// each of its mailboxes; 0 is no limit.
	Hourly int `json:"hourly,omitempty"`
	// Together is to how many all of them can write together; 0 is no limit.
	Together int `json:"together,omitempty"`
}

// Domain is a domain with mail here.
type Domain struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	// Receives says that the domain's mail leads here. Until then, mailboxes and
	// addresses are not used: mail for them goes to where the domain leads.
	Receives bool `json:"receives"`
	// LedFrom are the addresses of an old server that brings the domain's mail, too
	// (ADR-0064).
	LedFrom []netip.Addr `json:"led_from,omitempty"`
	// Boxes are the names of mailboxes, such as anna, by which Dovecot has them.
	Boxes []string `json:"boxes,omitempty"`
	// Rules say how mailboxes want their mail sorted, by their names.
	Rules map[string]Rule `json:"rules,omitempty"`
	// Forwards are addresses that lead to others.
	Forwards []Forward `json:"forwards,omitempty"`
	// Rest gets what no mailbox and no address takes; empty to refuse it.
	Rest string `json:"rest,omitempty"`
	// Selector and Key, a private key as PEM, sign what the domain sends.
	Selector string `json:"selector,omitempty"`
	Key      string `json:"key,omitempty"`
}

// Forward is an address that leads to others.
type Forward struct {
	Name string   `json:"name"`
	To   []string `json:"to"`
}

// view is a World that is looked up quickly.
type view struct {
	World
	projects map[uint32]string
	hourly   map[string]int // by the project's name
	together map[string]int // as well
	stopped  map[string]bool
	domains  map[string]*domain
}

type domain struct {
	Domain
	boxes    map[string]bool
	forwards map[string][]string
	signer   crypto.Signer
}

func newView(w World) (*view, error) {
	v := &view{World: w, projects: map[uint32]string{}, hourly: map[string]int{}, together: map[string]int{}, stopped: map[string]bool{}, domains: map[string]*domain{}}
	if w.Host == "" || len(w.Seal) < 16 {
		return nil, errors.New("maild: the file names no host, or has no seal")
	}
	for _, p := range w.Projects {
		v.projects[p.UID], v.hourly[p.Name], v.together[p.Name] = p.Name, p.Hourly, p.Together
		// Dovecot sends as this user, when somebody who is away has an answer sent.
		if id, err := post.UserID(p.UID); err == nil {
			v.projects[id] = p.Name
		}
	}
	for _, s := range w.Stopped {
		v.stopped[s] = true
	}
	for _, d := range w.Domains {
		in := &domain{Domain: d, boxes: map[string]bool{}, forwards: map[string][]string{}}
		for _, b := range d.Boxes {
			in.boxes[b] = true
		}
		for _, f := range d.Forwards {
			in.forwards[f.Name] = f.To
		}
		if d.Key != "" {
			var err error
			if in.signer, err = parseKey(d.Key); err != nil {
				return nil, fmt.Errorf("maild: the key of %s: %w", d.Name, err)
			}
		}
		v.domains[d.Name] = in
	}
	return v, nil
}

func parseKey(text string) (crypto.Signer, error) {
	b, _ := pem.Decode([]byte(text))
	if b == nil {
		return nil, errors.New("it is no PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("it cannot sign")
	}
	return s, nil
}

// split cuts an address into its name, without what comes after a "+", and its
// domain, both in lower case.
func split(address string) (name, domain string, ok bool) {
	i := strings.LastIndexByte(address, '@')
	if i < 0 {
		return "", "", false
	}
	name, domain = strings.ToLower(address[:i]), strings.ToLower(address[i+1:])
	if at, _, plus := strings.Cut(name, "+"); plus && at != "" {
		name = at
	}
	return name, domain, domain != ""
}

// receives reports whether the mail of a domain ends here. The server's own name
// is such a domain, for reports of failure and for whoever looks after it.
func (v *view) receives(domain string) bool {
	d := v.domains[strings.ToLower(domain)]
	return d != nil && d.Receives || strings.EqualFold(domain, v.Host)
}

// awaits reports whether a domain is to be here, and leads elsewhere yet.
func (v *view) awaits(domain string) bool {
	d := v.domains[strings.ToLower(domain)]
	return d != nil && !d.Receives
}

// box reports whether an address is a mailbox here.
func (v *view) box(address string) bool {
	name, domain, ok := split(address)
	d := v.domains[domain]
	return ok && d != nil && d.Receives && d.boxes[name]
}

// caretaker are the names that every domain has to have, for whoever looks after
// it (RFC 2142).
var caretaker = []string{"postmaster", "abuse", "hostmaster", "webmaster"}

// leads returns where an address here leads: to a mailbox, which leads to itself and
// may have copies sent to others, or only to others. It returns nothing for one that is not here or does not exist.
func (v *view) leads(address string) []string {
	name, domain, ok := split(address)
	if !ok || !v.receives(domain) {
		return nil
	}
	if domain == strings.ToLower(v.Host) {
		if first, ok := v.unseal(address); ok {
			return []string{first}
		}
		if v.Contact != "" && (slices.Contains(caretaker, name) || name == "root" || name == "mailer-daemon") {
			return []string{v.Contact}
		}
		return nil
	}
	d := v.domains[domain]
	switch to := d.forwards[name]; {
	case d.boxes[name]:
		// With what comes after a "+", which its owner may want to sort by.
		return append([]string{strings.ToLower(address)}, to...)
	case len(to) > 0:
		return to
	case v.report(address):
		// It is read, and comes to nobody.
		return []string{strings.ToLower(address)}
	case d.Rest != "":
		return []string{d.Rest}
	case v.Contact != "" && slices.Contains(caretaker[:2], name):
		return []string{v.Contact}
	}
	return nil
}

// may reports whether a mailbox may send from an address: from its own, and from
// those that lead to it.
func (v *view) may(box, address string) bool {
	boxName, boxDomain, ok := split(box)
	if !ok {
		return false
	}
	own := boxName + "@" + boxDomain
	name, domain, ok := split(address)
	if !ok {
		return false
	}
	if name+"@"+domain == own {
		return true
	}
	d := v.domains[domain]
	if d == nil {
		return false
	}
	from := v.domains[boxDomain]
	if from == nil || from.Project != d.Project {
		return false // a stranger may let an address lead here, too
	}
	return slices.Contains(d.forwards[name], own) && !d.boxes[name] || d.Rest == own && !d.boxes[name] && d.forwards[name] == nil
}

// store reads the file again when it is another one.
type store struct {
	file string
	mu   sync.Mutex
	at   time.Time
	size int64
	view *view
	fail error
}

// errNoWorld says that there is no file, or none that can be read.
var errNoWorld = errors.New("maild: nothing is known of this server's mail yet")

// now returns what is known. A file that cannot be read leaves what was known.
func (s *store) now() (*view, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, err := os.Stat(s.file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.fail = errNoWorld
	case err != nil:
		s.fail = err
	case in.ModTime().Equal(s.at) && in.Size() == s.size:
	default:
		var w World
		var v *view
		b, err := os.ReadFile(s.file)
		if err == nil {
			err = json.Unmarshal(b, &w)
		}
		if err == nil {
			v, err = newView(w)
		}
		if s.fail = err; err == nil {
			s.view, s.at, s.size = v, in.ModTime(), in.Size()
		}
	}
	if s.view == nil {
		return nil, errors.Join(errNoWorld, s.fail)
	}
	return s.view, nil
}
