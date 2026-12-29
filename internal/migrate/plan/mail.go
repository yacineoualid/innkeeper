// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"cmp"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// The mail of an account (ADR-0061).

// MailDomain is a domain whose mail comes here.
type MailDomain struct {
	Name string
	// Key signs what the domain sends, unless it is nil: then it gets a new one.
	Key *post.Key
	// Rest is who gets what no mailbox and no address takes; empty to refuse it.
	Rest      string
	Boxes     []Mailbox
	Addresses []MailAddress
}

// Mailbox is a mailbox to make, and to fill.
type Mailbox struct {
	Name string
	Size uint64
	// Hash is its password as Dovecot has it, or empty.
	Hash string
	// From is its folder in the archive's mail, such as example.com/info, or
	// cpmove.OwnMailbox; empty for one whose messages do not come.
	From string
	// Rules answer mail while its owner is away, as a Sieve script.
	Rules string
}

// MailAddress sends mail on to others.
type MailAddress struct {
	Name string
	To   []string
}

// OldPassword is what a password is called that came along.
const OldPassword = "From the old server" //nolint:gosec // a name, not a password

// mail says what becomes of the account's mail. It comes before the zones, which
// have no records of the old server's mail then.
func (p *maker) mail() {
	m := p.m.Mail
	own := p.m.Account.User // the mailbox of the account itself
	main := ""
	kinds := map[string]cpmove.DomainKind{}
	for _, d := range p.m.Domains {
		kinds[d.Name] = d.Kind
		if d.Kind == cpmove.DomainMain {
			main = d.Name
		}
	}
	byDomain := map[string]*MailDomain{}
	domainOf := func(address string) (name string, d *MailDomain) {
		name, domain, _ := strings.Cut(address, "@")
		if byDomain[domain] == nil {
			byDomain[domain] = &MailDomain{Name: domain}
		}
		return name, byDomain[domain]
	}
	leadsToOwn := false
	for _, f := range m.Forwarders {
		for _, t := range f.To {
			// Every domain has this until somebody changes it, so it says something only
			// if there is mail.
			leadsToOwn = leadsToOwn || t.Kind == cpmove.DestLocal && t.Value == own && !strings.HasPrefix(f.From, "*@")
		}
	}
	for _, a := range m.Accounts {
		name, d := domainOf(a.Address)
		if _, err := post.CheckName(name); err != nil {
			p.line(Mail, Stays, a.Address, "A mailbox here cannot have this name: %v.", err)
			continue
		}
		p.mailbox(d, name, a)
	}
	if main != "" && (m.DefaultMessages > 0 || leadsToOwn) {
		_, d := domainOf(own + "@" + main)
		if !slices.ContainsFunc(d.Boxes, func(b Mailbox) bool { return b.Name == own }) {
			d.Boxes = append(d.Boxes, Mailbox{Name: own, Size: mailSize(0, m.DefaultMailboxBytes, p.f.Disk), From: cpmove.OwnMailbox})
			p.line(Mail, Changes, own+"@"+main, "The account's own mailbox, with %s. It has no password here: make one if somebody is to read it.", counted(int(m.DefaultMessages), "message", "messages")) //nolint:gosec // a count
		}
	}
	p.answers(byDomain)
	rests := map[string]cpmove.Forwarder{}
	for _, f := range m.Forwarders {
		if domain, ok := strings.CutPrefix(f.From, "*@"); ok {
			rests[domain] = f
			continue
		}
		p.address(f, main, domainOf)
	}
	p.unloop(byDomain)
	for _, domain := range slices.Sorted(maps.Keys(rests)) {
		f, d := rests[domain], byDomain[domain]
		if d == nil && !slices.ContainsFunc(f.To, func(t cpmove.Destination) bool { return t.Kind == cpmove.DestAddress }) {
			continue // nobody has mail there
		}
		_, d = domainOf("x@" + domain)
		p.restOf(f, d, main, byDomain)
	}
	for _, a := range m.DomainAliases {
		p.line(Mail, Stays, a.From, "All its addresses lead to those of %s. Here, each address is made by itself.", a.To)
	}
	for _, name := range slices.Sorted(maps.Keys(byDomain)) {
		p.mailDomain(byDomain[name], kinds[name])
	}
	if len(m.FilterDomains) > 0 {
		p.line(Mail, Stays, "filters", "Rules by which mail is sorted, for %s. Make them again in webmail.", strings.Join(clip(m.FilterDomains), ", "))
	}
	if m.Format != "" && m.Format != "maildir" && len(p.Mail) > 0 {
		p.line(Mail, Changes, "messages", "The old server keeps messages in another way (%s), which cannot come out of an archive. The mailboxes come empty: fetch their messages over IMAP then.", m.Format)
	}
}

// mailSize is how large a mailbox is to be: as before, or with room for as much
// again as is in it.
func mailSize(before, used int64, disk uint64) uint64 {
	size := uint64(max(before, 0)) //nolint:gosec // not negative
	if size == 0 {
		size = max(post.UsualSize, 2*uint64(max(used, 0))) //nolint:gosec // as above
	}
	if disk > 0 {
		size = min(size, disk)
	}
	return min(max(size, post.MinSize), post.MaxSize)
}

// crypted are the hashes of passwords that Dovecot takes over: crypt(3)'s, but for
// the oldest, which has only eight characters.
var crypted = regexp.MustCompile(`^\$(1|5|6|2[aby])\$(?:rounds=([0-9]{1,9})\$)?(?:([0-9]{2})\$)?[./A-Za-z0-9$]{8,150}$`)

// Whoever made a hash chose how long a try takes. More than this, some tenths of a
// second, would let them keep the server busy.
const (
	maxRounds = 200000
	maxCost   = 13
)

// takesHash reports whether a hash can be a mailbox's.
func takesHash(h string) bool {
	m := crypted.FindStringSubmatch(h)
	if m == nil {
		return false
	}
	rounds, _ := strconv.Atoi(m[2])
	cost, _ := strconv.Atoi(m[3])
	if m[1][0] == '2' {
		return cost > 0 && cost <= maxCost
	}
	return rounds <= maxRounds
}

func (p *maker) mailbox(d *MailDomain, name string, a cpmove.MailAccount) {
	b := Mailbox{Name: name, Size: mailSize(a.QuotaBytes, a.MailboxBytes, p.f.Disk), From: d.Name + "/" + name}
	word, why := Comes, counted(int(a.Messages), "message", "messages")+", with its password." //nolint:gosec // a count
	if h := p.c.Mailboxes[a.Address]; takesHash(h) {
		b.Hash = "{CRYPT}" + h
	} else {
		word, why = Changes, counted(int(a.Messages), "message", "messages")+". Its password cannot be taken over: make a new one." //nolint:gosec // a count
		if a.PasswordScheme == "locked" {
			why = counted(int(a.Messages), "message", "messages") + ". Nobody could sign in to it there: make a password if somebody is to." //nolint:gosec // a count
		}
	}
	if f := p.m.Mail.Format; f != "" && f != "maildir" {
		b.From = ""
	}
	if a.MailboxBytes > 0 && uint64(a.MailboxBytes) >= b.Size {
		word = Changes
		why += fmt.Sprintf(" It holds %d MB, and has room for %d MB here: new mail is refused until there is room.", a.MailboxBytes>>20, b.Size>>20)
	}
	d.Boxes = append(d.Boxes, b)
	p.line(Mail, word, a.Address, "%s", why)
}

// address takes over a forwarder.
func (p *maker) address(f cpmove.Forwarder, main string, domainOf func(string) (string, *MailDomain)) {
	var to, left []string
	refused := false
	for _, t := range f.To {
		switch t.Kind {
		case cpmove.DestAddress:
			a, err := post.CheckAddress(t.Value)
			if err == nil && !strings.EqualFold(a, f.From) && !slices.ContainsFunc(to, func(o string) bool { return strings.EqualFold(o, a) }) {
				to = append(to, a)
			}
		case cpmove.DestLocal:
			if t.Value == p.m.Account.User && main != "" {
				to = append(to, t.Value+"@"+main)
			} else {
				left = append(left, "a user of the old server")
			}
		case cpmove.DestPipe:
			left = append(left, "a program")
		case cpmove.DestFile:
			left = append(left, "a file")
		case cpmove.DestFail, cpmove.DestBlackhole:
			refused = true
		case cpmove.DestAutorespond: // see answers
		}
	}
	name, d := domainOf(f.From)
	_, err := post.CheckName(name)
	if slices.ContainsFunc(d.Addresses, func(a MailAddress) bool { return a.Name == name }) {
		return // it is in two files: the first counts, as in Exim
	}
	switch {
	case len(to) == 0 && len(left) == 0 && refused:
		p.line(Mail, Stays, f.From, "Its mail was thrown away or refused. Here, mail to an address that does not exist is refused.")
		return
	case len(to) == 0 && len(left) == 0:
		return
	case len(to) == 0:
		p.line(Mail, Stays, f.From, "It led to %s, which addresses here cannot.", strings.Join(left, " and to "))
		return
	case err != nil:
		p.line(Mail, Stays, f.From, "An address here cannot have this name: %v.", err)
		return
	case len(to) > post.MaxTargets:
		to = to[:post.MaxTargets]
		left = append(left, "more addresses than one can lead to here")
	}
	d.Addresses = append(d.Addresses, MailAddress{Name: name, To: to})
	word, why := Comes, "It leads to "+strings.Join(clip(to), ", ")+"."
	if slices.ContainsFunc(d.Boxes, func(b Mailbox) bool { return b.Name == name }) {
		why = "Copies of its mail go to " + strings.Join(clip(to), ", ") + "."
	}
	if len(left) > 0 {
		word = Changes
		why += " It also led to " + strings.Join(left, " and to ") + ", which addresses here cannot."
	}
	p.line(Mail, word, f.From, "%s", why)
}

// unloop takes out targets that lead back to the address from which they come, over any
// number of addresses. The old server may have borne them; here they are refused.
func (p *maker) unloop(all map[string]*MailDomain) {
	before := map[string][]string{} // as it was there, whatever is taken out below
	for domain, d := range all {
		for _, a := range d.Addresses {
			before[a.Name+"@"+domain] = a.To
		}
	}
	for _, domain := range slices.Sorted(maps.Keys(all)) {
		d := all[domain]
		for i := range d.Addresses {
			own := d.Addresses[i].Name + "@" + domain
			var kept, out []string
			for _, t := range d.Addresses[i].To {
				seen, todo, back := map[string]bool{}, []string{t}, false
				for len(todo) > 0 && !back {
					name, at, _ := strings.Cut(strings.ToLower(todo[0]), "@")
					name, _, _ = strings.Cut(name, "+")
					at, todo = name+"@"+at, todo[1:]
					back = at == own
					if !seen[at] {
						seen[at] = true
						todo = append(todo, before[at]...)
					}
				}
				if back {
					out = append(out, t)
				} else {
					kept = append(kept, t)
				}
			}
			if len(out) == 0 {
				continue
			}
			d.Addresses[i].To = kept
			for n := range p.Lines {
				if l := &p.Lines[n]; l.Part == Mail && l.Name == own && !strings.Contains(l.Why, " message") {
					l.Word, l.Why = Changes, "It leads to "+strings.Join(clip(kept), ", ")+". Not to "+strings.Join(clip(out), ", ")+": that leads back to it."
					if len(kept) == 0 {
						l.Word, l.Why = Stays, "It leads to "+strings.Join(clip(out), ", ")+", which leads back to it."
					}
				}
			}
		}
		d.Addresses = slices.DeleteFunc(d.Addresses, func(a MailAddress) bool { return len(a.To) == 0 })
	}
}

// restOf takes over who gets the mail to addresses that do not exist.
func (p *maker) restOf(f cpmove.Forwarder, d *MailDomain, main string, all map[string]*MailDomain) {
	exists := func(address string) bool {
		name, domain, _ := strings.Cut(strings.ToLower(address), "@")
		in := all[domain]
		return in == nil || slices.ContainsFunc(in.Boxes, func(b Mailbox) bool { return b.Name == name }) || slices.ContainsFunc(in.Addresses, func(a MailAddress) bool { return a.Name == name })
	}
	for _, t := range f.To {
		a := ""
		switch {
		case t.Kind == cpmove.DestAddress:
			a, _ = post.CheckAddress(t.Value)
		case t.Kind == cpmove.DestLocal && t.Value == p.m.Account.User && main != "" && p.m.Mail.DefaultMessages > 0:
			a = t.Value + "@" + main
		}
		if a != "" && exists(a) {
			d.Rest = a
			p.line(Mail, Comes, "all others at "+d.Name, "Mail to addresses that do not exist goes to %s.", a)
			return
		}
	}
	p.line(Mail, Comes, "all others at "+d.Name, "Mail to addresses that do not exist is refused.")
}

// mailDomain decides whether a domain's mail comes here.
func (p *maker) mailDomain(d *MailDomain, kind cpmove.DomainKind) {
	if len(d.Boxes) == 0 && len(d.Addresses) == 0 && d.Rest == "" {
		return
	}
	stays := func(why string, args ...any) {
		// Its lines are for nothing.
		p.Lines = slices.DeleteFunc(p.Lines, func(l Line) bool {
			return l.Part == Mail && (strings.HasSuffix(l.Name, "@"+d.Name) || l.Name == "all others at "+d.Name)
		})
		p.line(Mail, Stays, d.Name, "%s and %s. "+why, append([]any{counted(len(d.Boxes), "mailbox", "mailboxes"), counted(len(d.Addresses), "address that leads to others", "addresses that lead to others")}, args...)...)
	}
	elsewhere := p.mailLeads(d.Name)
	switch {
	case p.f.NoMail != "":
		stays("There can be no mail here: %s.", p.f.NoMail)
		return
	case kind == "" || kind == cpmove.DomainOther:
		stays("The account does not have this domain.")
		return
	case p.out[d.Name]:
		stays("You left the domain out.")
		return
	case elsewhere != "":
		stays("Its mail goes to %s, and not to the old server. So they get no mail there. Look whether somebody needs what is in them.", elsewhere)
		return
	}
	if p.f.WhoseMail != nil && !p.f.Had.hasMail(d.Name) {
		if whose := p.f.WhoseMail(d.Name); whose != "" {
			p.line(Mail, Decide, d.Name, "%s", whose+p.elsewhere("the domain"))
			return
		}
	}
	d.Key = p.dkim(d.Name)
	p.Mail = append(p.Mail, *d)
	why := "Mail for it is taken here once its MX record leads here. Until then, it goes to the old server."
	if d.Key != nil {
		why += " The key that signs its mail comes along."
	}
	p.line(Mail, Comes, d.Name, "%s", why)
}

// mailLeads returns where the mail of a domain goes, as its zone has it, if that is
// not the old server.
func (p *maker) mailLeads(domain string) string {
	all, _, err := zone.ReadFile(domain, p.c.Zones[domain])
	if err != nil || len(all) == 0 {
		return ""
	}
	old, first := p.oldAddresses(all), ""
	for _, r := range all {
		if r.Type != "MX" || r.Name != zone.Top {
			continue
		}
		host := strings.TrimSuffix(r.Data[strings.LastIndexByte(r.Data, ' ')+1:], ".")
		if p.oldHost(domain, host, all, old) {
			return ""
		}
		first = cmp.Or(first, host)
	}
	return first
}

// oldHost reports whether a name in a zone leads to the old server. One outside of it
// is somebody else's, as nobody is asked here.
func (p *maker) oldHost(domain, host string, all []zone.Record, old map[string]bool) bool {
	for range 5 { // a CNAME may lead to another
		name, ok := zone.Relative(domain, host)
		if !ok {
			return false
		}
		next := ""
		for _, r := range all {
			switch {
			case r.Name != name:
			case (r.Type == "A" || r.Type == "AAAA") && old[r.Data]:
				return true
			case r.Type == "CNAME":
				next = strings.TrimSuffix(r.Data, ".")
			}
		}
		if next == "" {
			return false
		}
		host = next
	}
	return false
}

// dkimSelector is what cPanel calls its keys.
const dkimSelector = "default"

// dkim takes over the key with which the old server signed, or returns nil.
func (p *maker) dkim(domain string) *post.Key {
	b, _ := pem.Decode([]byte(p.c.DKIM[domain]))
	if b == nil {
		return nil
	}
	var key any
	key, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		key, err = x509.ParsePKCS1PrivateKey(b.Bytes)
	}
	k, ok := key.(*rsa.PrivateKey)
	if err != nil || !ok || k.N.BitLen() < 1024 || k.N.BitLen() > 4096 {
		return nil
	}
	private, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil
	}
	public, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return nil
	}
	return &post.Key{
		Selector: dkimSelector, Record: "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(public),
		Private: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
	}
}

// answers gives mailboxes the answers that their addresses had while somebody is
// away.
func (p *maker) answers(all map[string]*MailDomain) {
	for _, a := range p.c.Answers {
		name, domain, _ := strings.Cut(a.Address, "@")
		var box *Mailbox
		if d := all[domain]; d != nil {
			if i := slices.IndexFunc(d.Boxes, func(b Mailbox) bool { return b.Name == name }); i >= 0 {
				box = &d.Boxes[i]
			}
		}
		rules, until, err := answerRules(a)
		switch {
		case box == nil:
			p.line(Mail, Stays, a.Address, "It answers mail by itself, and has no mailbox. Answers are made in a mailbox here: make one for it.")
		case err != nil:
			p.line(Mail, Stays, a.Address, "It answers mail by itself. That cannot be taken over: %v. Make it again in webmail.", err)
		case !until.IsZero() && until.Before(p.f.Now):
			// Over long ago.
		default:
			box.Rules = rules
			p.line(Mail, Changes, a.Address, "It answers mail by itself. Everybody who writes gets the answer once in %d days here.", answerDays)
		}
	}
}

const (
	answerDays = 3
	maxAnswer  = 20000
)

// answerRules makes the script that webmail understands of an autoresponder: some
// fields, an empty line, and the text; and beside it its first and last second.
func answerRules(a cpmove.Answer) (rules string, until time.Time, err error) {
	text := strings.ReplaceAll(a.Text, "\r\n", "\n")
	subject, body, html := "", text, false
	if m, err := mail.ReadMessage(strings.NewReader(text)); err == nil {
		subject = m.Header.Get("Subject")
		html = strings.Contains(strings.ToLower(m.Header.Get("Content-Type")), "text/html")
		r := m.Body
		if strings.EqualFold(m.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
			r = quotedprintable.NewReader(m.Body)
		}
		b, err := io.ReadAll(io.LimitReader(r, maxAnswer+1))
		if err != nil {
			return "", until, errors.New("its text cannot be read")
		}
		body = string(b)
	}
	if html {
		body = withoutTags(body)
	}
	// What cPanel puts in, who wrote and about what, goes.
	clean := strings.NewReplacer("%subject%", "", "%from%", "", "%email%", "")
	body = strings.TrimSpace(printable(clean.Replace(body)))
	subject = strings.TrimRight(strings.Join(strings.Fields(printable(clean.Replace(subject))), " "), " :-")
	switch {
	case body == "":
		return "", until, errors.New("it has no text")
	case len(body) > maxAnswer:
		return "", until, errors.New("its text is too long")
	}
	from, until := answerTimes(a.Settings)
	require, test := []string{"vacation"}, "true"
	var tests []string
	day := func(op string, t time.Time) {
		tests = append(tests, `currentdate :zone "+0000" :value "`+op+`" "iso8601" "`+t.UTC().Format("2006-01-02T15:04:05Z")+`"`)
	}
	if !from.IsZero() {
		day("ge", from)
	}
	if !until.IsZero() {
		day("le", until)
	}
	if len(tests) > 0 {
		require = append(require, "date", "relational")
		test = "allof (" + strings.Join(tests, ", ") + ")"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "require [%q", require[0])
	for _, r := range require[1:] {
		fmt.Fprintf(&b, ",%q", r)
	}
	fmt.Fprintf(&b, "];\n# rule:[Away]\nif %s\n{\n\tvacation :days %d", test, answerDays)
	if subject != "" {
		b.WriteString(" :subject " + sieveString(subject))
	}
	b.WriteString(" " + sieveString(body) + ";\n}\n")
	return b.String(), until, nil
}

func sieveString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// printable leaves out what a text has no use for.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

var (
	tagRE   = regexp.MustCompile(`(?s)<(script|style)\b.*?</(script|style)>|<[^>]*>`)
	breakRE = regexp.MustCompile(`(?i)<(br|/p|/div|/li|/h[1-6])\b[^>]*>`)
)

// withoutTags makes plain text of HTML, as an answer here is.
func withoutTags(s string) string {
	s = tagRE.ReplaceAllString(breakRE.ReplaceAllString(s, "\n"), "")
	return strings.NewReplacer("&nbsp;", " ", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&amp;", "&").Replace(s)
}

// answerTimes reads the first and the last second of an answer, as JSON or as lines
// with a colon; each is zero if there is none.
func answerTimes(settings string) (from, until time.Time) {
	fields := map[string]string{}
	var j map[string]any
	if json.Unmarshal([]byte(settings), &j) == nil {
		for k, v := range j {
			fields[strings.ToLower(k)] = strings.TrimSuffix(fmt.Sprint(v), ".0")
			if n, ok := v.(float64); ok {
				fields[strings.ToLower(k)] = strconv.FormatInt(int64(n), 10)
			}
		}
	} else {
		for l := range strings.SplitSeq(settings, "\n") {
			if i := strings.IndexAny(l, ":="); i > 0 {
				fields[strings.ToLower(strings.TrimSpace(l[:i]))] = strings.Trim(strings.TrimSpace(l[i+1:]), `"'`)
			}
		}
	}
	at := func(k string) time.Time {
		if n, err := strconv.ParseInt(fields[k], 10, 64); err == nil && n > 0 && n < 1<<40 {
			return time.Unix(n, 0)
		}
		return time.Time{}
	}
	return at("start"), at("stop")
}
