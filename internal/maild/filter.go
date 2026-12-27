// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/mail"
	"net/netip"
	"slices"
	"strings"

	"github.com/emersion/go-msgauth/dkim"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// filter sees all messages that somebody here sends.
type filter struct {
	known  *store
	limits *limits
	// judge says what is spam.
	judge *judge
	log   *slog.Logger
	// reports is nil to take none in.
	reports *reports
	// owner says whose program is at the other end of a connection from this
	// machine.
	owner func(server, client *net.TCPAddr) (uint32, error)
	// local reports whether an address is one of this machine's.
	local func(netip.Addr) bool
}

// author is who sends: a mailbox, a project's program, or the server itself.
type author struct {
	box, project string
}

func (a author) name() string { return cmp.Or(a.box, a.project, "the server") }

// projectOf is the project of whoever sends.
func (v *view) projectOf(a author) string {
	if _, domain, ok := split(a.box); ok && v.domains[domain] != nil {
		return v.domains[domain].Project
	}
	return a.project
}

// most is to how many recipients an hour somebody can write: as the project's plan has it,
// each mailbox for itself.
func (v *view) most(a author) int { return v.hourly[v.projectOf(a)] }

// outgoing is a message that somebody here sends.
type outgoing struct {
	f      *filter
	client client
	view   *view
	author author
	from   string // the envelope's sender
	// to is how many recipients there are, and away how many of them are on other
	// servers.
	to, away int
	change   change
	signer   *dkim.Signer
	domain   string // for which it is signed
	// text is the message for Rspamd.
	text spool
}

func (f *filter) begin(c client) letter { return &unknown{f: f, client: c} }

// unknown is a message of which nobody knows yet whether it comes in or goes out.
type unknown struct {
	letter
	f      *filter
	client client
}

func (u *unknown) sender(address string, macros map[string]string) verdict {
	view, err := u.f.known.now()
	if err != nil {
		u.f.log.Error("cannot look at a message", "error", err)
		return tryNow
	}
	from := u.client.from
	switch {
	case u.client.server.Port() == ForwardedPort:
		if by, v := u.f.whose(u.client, view); v.say != sayContinue {
			return v
		} else if by.project != "" {
			return refuse("550 5.7.1 This is no way for a project's mail")
		}
		u.letter = &forwarded{f: u.f}
	case macros["auth_authen"] != "", !from.IsValid(), from.Addr().IsLoopback(), u.f.local(from.Addr()):
		u.letter = &outgoing{f: u.f, client: u.client, view: view}
	default:
		u.letter = &incoming{f: u.f, client: u.client, view: view}
	}
	return u.letter.sender(address, macros)
}

func (u *unknown) drop() {
	if u.letter != nil {
		u.letter.drop()
	}
}

// whose says which program sends from this machine. A project is known by its
// user, which nobody but the kernel says.
func (f *filter) whose(c client, v *view) (author, verdict) {
	if !c.server.IsValid() {
		f.log.Error("Postfix does not say where a program is connected", "client", c.from)
		return author{}, tryNow
	}
	uid, err := f.owner(net.TCPAddrFromAddrPort(c.server), net.TCPAddrFromAddrPort(c.from))
	if err != nil {
		f.log.Warn("cannot see whose program sends", "client", c.from, "error", err)
		return author{}, tryNow
	}
	if p := v.projects[uid]; p != "" {
		return author{project: p}, goOn
	}
	if uid >= account.MinUID {
		return author{}, refuse("550 5.7.1 This project may not send mail")
	}
	return author{}, goOn
}

func (o *outgoing) sender(address string, macros map[string]string) verdict {
	o.from = address
	if user := strings.ToLower(macros["auth_authen"]); user != "" {
		if name, domain, ok := split(user); !ok || o.view.domains[domain] == nil || !o.view.domains[domain].boxes[name] {
			return refuse("550 5.7.1 There is no mailbox %s", user)
		}
		o.author.box = user
		if address != "" && !o.view.may(user, address) {
			return refuse("553 5.7.1 %s may not send as %s", user, address)
		}
	} else {
		var v verdict
		if o.author, v = o.f.whose(o.client, o.view); v.say != sayContinue {
			return v
		}
	}
	if p := o.author.project; p != "" && address != "" && !o.view.owns(p, address) {
		o.change.sender = o.view.address(p)
	}
	return goOn
}

// owns reports whether an address is under one of a project's domains.
func (v *view) owns(project, address string) bool {
	_, domain, ok := split(address)
	d := v.domains[domain]
	return ok && d != nil && d.Project == project
}

// address is the one from which a project sends when its programs name another's.
func (v *view) address(project string) string {
	var own []string
	for _, d := range v.Domains {
		if d.Project == project {
			own = append(own, d.Name)
		}
	}
	if len(own) == 0 {
		return project + "@" + v.Host
	}
	return project + "@" + slices.Min(own)
}

func (o *outgoing) recipient(address string) verdict {
	if o.author == (author{}) {
		return goOn // the server's own reports
	}
	if o.view.report(address) {
		return refuse("550 5.7.1 This address takes other providers' reports only")
	}
	if o.view.stopped[o.author.name()] {
		return o.not("a stopped sender wants to send", address, refuse("554 5.7.1 %s cannot send mail for now: the section Email of the panel says why", o.author.name()))
	}
	if most := o.view.most(o.author); !o.f.limits.take(o.author.name(), most) {
		return o.not("a sender has to wait", address, refuse("450 4.7.1 %s has written to %d in an hour, which is the most: please try again later", o.author.name(), most))
	}
	project := o.view.projectOf(o.author)
	if most := o.view.together[project]; !o.f.limits.take("all of "+project, most) {
		return o.not("a sender has to wait", address, refuse("450 4.7.1 %s has written to %d in an hour with all of its mailboxes, which is the most for now: please try again later", project, most))
	}
	o.to++
	if _, domain, ok := split(address); ok && !o.view.receives(domain) {
		o.away++
	}
	return goOn
}

// not logs that a message is not taken. Postfix does so too, and does not know whose a
// project's message is: whoever asks what became of it reads it here.
func (o *outgoing) not(what, to string, v verdict) verdict {
	o.f.log.Info(what, "sender", o.author.name(), "project", o.author.project, "mailbox", o.author.box, "from", o.from, "to", to, "said", v.text)
	return v
}

// words reads encoded names in headers. One in letters that Go does not know stays
// as it is.
var words = &mime.WordDecoder{CharsetReader: func(string, io.Reader) (io.Reader, error) { return nil, errors.New("unknown letters") }}

const notSent = "a message is not sent"

func (o *outgoing) head(headers []header) verdict {
	o.text.over = !o.view.Look || o.author == author{}
	o.keep(headLines(headers))
	var from, replyTo string
	for _, h := range headers {
		switch {
		case strings.EqualFold(h.name, "From"):
			if o.change.first {
				return o.not(notSent, "", refuse("550 5.6.0 The message has more than one From"))
			}
			from, o.change.first = h.value, true
		case strings.EqualFold(h.name, "Reply-To"):
			replyTo = h.value
		}
	}
	var is []*mail.Address
	if o.change.first {
		var err error
		if is, err = (&mail.AddressParser{WordDecoder: words}).ParseList(unfold(from)); err != nil {
			return o.not(notSent, "", refuse("550 5.6.0 The From of the message cannot be read"))
		}
	}
	signAs := ""
	switch {
	case o.author.box != "":
		for _, a := range is {
			if !o.view.may(o.author.box, a.Address) {
				return refuse("550 5.7.1 %s may not send as %s", o.author.box, a.Address)
			}
		}
		if len(is) == 0 {
			o.change.from = o.author.box
			is = []*mail.Address{{Address: o.author.box}}
		}
		signAs = is[0].Address
	case o.author.project != "":
		signAs = o.turn(is, replyTo == "")
	case len(is) > 0:
		signAs = is[0].Address
	}
	return o.sign(signAs, headers)
}

// unfold puts a header's value on one line.
func unfold(value string) string {
	return strings.Join(strings.FieldsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' }), " ")
}

// turn has a project's message come from the project itself if it names somebody
// else, as contact forms do: "Anna via example.com", with Anna in Reply-To. It
// returns the address that the message is from now.
func (o *outgoing) turn(is []*mail.Address, reply bool) string {
	p, v := o.author.project, o.view
	if len(is) > 0 && !slices.ContainsFunc(is, func(a *mail.Address) bool { return !v.owns(p, a.Address) }) {
		return is[0].Address
	}
	own := cmp.Or(o.change.sender, o.from)
	if own == "" {
		own = v.address(p)
	}
	_, domain, _ := split(own)
	turned := mail.Address{Address: own}
	if len(is) > 0 {
		turned.Name = cmp.Or(is[0].Name, is[0].Address) + " via " + domain
		if reply {
			var to []string
			for _, a := range is {
				to = append(to, a.String())
			}
			o.change.add = append(o.change.add, header{"Reply-To", strings.Join(to, ", ")})
		}
	}
	o.change.from = turned.String()
	return own
}

// signed are the headers that a signature covers, if a message has them.
var signed = []string{
	"From", "Reply-To", "To", "Cc", "Subject", "Date", "Message-ID", "In-Reply-To", "References",
	"MIME-Version", "Content-Type", "Content-Transfer-Encoding", "List-Id", "List-Unsubscribe", "List-Unsubscribe-Post",
}

// sign begins the signature for the domain of an address, if there is a key.
func (o *outgoing) sign(as string, headers []header) verdict {
	_, domain, ok := split(as)
	d := o.view.domains[domain]
	if !ok || d == nil || d.signer == nil {
		return goOn
	}
	// As they will be once the changes are made.
	list := slices.Clone(headers)
	for i, h := range list {
		if strings.EqualFold(h.name, "From") && o.change.from != "" {
			list[i].value = o.change.from
		}
	}
	if o.change.from != "" && !o.change.first {
		list = append(list, header{"From", o.change.from})
	}
	list = append(list, o.change.add...)
	var keys []string
	var head strings.Builder
	for _, h := range list {
		if slices.ContainsFunc(signed, func(s string) bool { return strings.EqualFold(s, h.name) }) {
			keys = append(keys, h.name)
		}
		head.WriteString(h.name + ": " + strings.ReplaceAll(strings.ReplaceAll(h.value, "\r\n", "\n"), "\n", "\r\n") + "\r\n")
	}
	head.WriteString("\r\n")
	s, err := dkim.NewSigner(&dkim.SignOptions{
		Domain: domain, Selector: d.Selector, Signer: d.signer,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: dkim.CanonicalizationRelaxed, HeaderKeys: keys,
	})
	if err != nil {
		o.f.log.Error("cannot sign a message", "domain", domain, "error", err)
		return tryNow
	}
	o.signer, o.domain = s, domain
	if _, err := io.WriteString(s, head.String()); err != nil {
		o.f.log.Error("cannot sign a message", "domain", domain, "error", err)
		return tryNow
	}
	return goOn
}

// keep adds to what Rspamd is shown. Without it, the message goes out all the same.
func (o *outgoing) keep(text []byte) {
	if _, err := o.text.Write(text); err != nil {
		o.f.log.Error("a message goes out unlooked at", "error", err)
		o.text.drop()
		o.text.over = true
	}
}

func (o *outgoing) body(chunk []byte) error {
	o.keep(chunk)
	if o.signer == nil {
		return nil
	}
	_, err := o.signer.Write(chunk)
	return err
}

func (o *outgoing) end(id string) (change, verdict) {
	if o.signer != nil {
		s := o.signer
		o.signer = nil
		if err := s.Close(); err != nil {
			o.f.log.Error("cannot sign a message", "domain", o.domain, "error", err)
			return change{}, tryNow
		}
		_, value, _ := strings.Cut(s.Signature(), ":")
		o.change.signature = strings.TrimSpace(value)
	}
	score, signs := o.look(id)
	o.f.log.Info("a message goes out", "message", id, "mailbox", o.author.box, "project", o.author.project,
		"recipients", o.to, "elsewhere", o.away, "signed", o.domain, "turned", o.change.from != "", "client", o.client.from.Addr().String(), "score", score, "signs", signs)
	return o.change, goOn
}

// look asks Rspamd how much a message looks like spam; -1 if it does not say. Many
// that do, from one sender, are a reason to stop it (ADR-0038, decision 11).
func (o *outgoing) look(id string) (score int, signs string) {
	if o.text.over {
		return -1, ""
	}
	body, err := o.text.read()
	if err == nil {
		var found finding
		// Who sends is known, so that nothing is held against their address.
		found, err = o.f.judge.look(context.Background(), map[string]string{
			"User": o.author.name(), "From": o.from, "Queue-Id": id, "MTA-Name": o.view.Host,
		}, o.text.size, body)
		if err == nil {
			return found.whole(), found.why()
		}
	}
	o.f.log.Warn("a message goes out unlooked at", "message", id, "error", err)
	return -1, ""
}

func (o *outgoing) drop() {
	o.text.drop()
	if o.signer != nil {
		_ = o.signer.Close()
		o.signer = nil
	}
}
