// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// Until here, this package only reads. What follows changes something on the old server,
// each time because somebody clicked (ADR-0064):
//
//   - whmapi1 mass_edit_dns_zone changes a record (zones.go)
//   - mkdir, tee, mv and rm write and remove two files with rules for Apache, for one account
//   - rebuildhttpdconf and restartsrv_httpd have Apache read them
//   - crontab stops an account's jobs, and starts them again
//   - whmapi1 set_service_proxy_backends and set_manual_mx_redirects lead visitors and mail
//     on, and the functions with unset before their names end that

const (
	scripts   = "/usr/local/cpanel/scripts/"
	includes  = "/etc/apache2/conf.d/userdata/"
	ourRules  = "innkeeper.conf"
	maxCron   = 1 << 20
	maxDomain = 300
)

// HerePath is where the new server says who it is. A paused site leaves it out, so that one
// can look whether visitors would get there, while they still wait.
const HerePath = edgeapi.HerePath

// PausedMark is in the page that a paused site shows, so that one can tell it.
const PausedMark = "<!-- innkeeper: this site is moving -->"

// pausedPage is what visitors get meanwhile. It is one line, and has no double quotes.
const pausedPage = `<!doctype html><html lang='en'>` + PausedMark + `<meta charset='utf-8'><meta name='viewport' content='width=device-width'><meta http-equiv='refresh' content='20'><meta name='robots' content='noindex'><title>One moment</title>` +
	`<style>body{font:1.1rem/1.5 system-ui,sans-serif;max-width:32rem;margin:20vh auto;padding:0 1rem}</style><h1>One moment</h1><p>This site is moving to another server, and is back in a few minutes. This page looks again by itself.</p></html>`

// clock is a time as Apache's TIME has it, on the old server's own clock.
var clock = regexp.MustCompile(`^20[0-9]{12}$`)

// rulesFor are the files with rules for the web server of one account: for visitors without
// and with encryption.
func rulesFor(name string) []string {
	return []string{includes + "std/2_4/" + name + "/" + ourRules, includes + "ssl/2_4/" + name + "/" + ourRules}
}

// pauseRules have all of an account's sites show a page, until a time. If nobody writes them
// again, they do nothing from then on.
func pauseRules(until string) string {
	return "# Written by Innkeeper: this account is moving to another server. After the time below,\n# this does nothing any more.\n" +
		"RewriteEngine On\nRewriteCond %{TIME} <" + until + "\n# By this address, Innkeeper looks whether visitors are led on, before they are.\nRewriteCond %{REQUEST_URI} !=" + HerePath + "\nRewriteRule ^ - [R=503,L]\nErrorDocument 503 \"" + pausedPage + "\"\n" +
		"<IfModule mod_headers.c>\nHeader always set Retry-After 60 \"expr=%{REQUEST_STATUS} == 503\"\nHeader always set Cache-Control no-store \"expr=%{REQUEST_STATUS} == 503\"\n</IfModule>\n"
}

// Here is where the new server answers, with and without encryption.
type Here struct {
	Address     netip.Addr
	HTTPS, HTTP uint16
}

// leadRules pass all requests on to the new server, with the name that the visitor asked for:
// those without encryption as they came, so that a name without a certificate works, and can
// get one.
func leadRules(to Here) (plain, secure string) {
	const what, how = "# Written by Innkeeper: this account has moved to another server.\n", "ProxyPreserveHost On\nProxyAddHeaders On\nAllowEncodedSlashes NoDecode\nProxyPass / "
	at := func(scheme string, port, usual uint16) string {
		return scheme + "://" + strings.TrimSuffix(netip.AddrPortFrom(to.Address, port).String(), fmt.Sprintf(":%d", usual)) + "/ nocanon retry=0\n"
	}
	return what + how + at("http", to.HTTP, 80),
		what + "SSLProxyEngine On\n# It is known by its address, which this server connects to.\nSSLProxyVerify none\nSSLProxyCheckPeerName Off\nSSLProxyCheckPeerExpire Off\n" + how + at("https", to.HTTPS, 443)
}

// Pause implements Panel.
func (p CPanel) Pause(ctx context.Context, c Runner, name string, last time.Duration) error {
	if err := CheckAccount(name); err != nil {
		return err
	}
	b, err := output(ctx, c, maxPassed, "date", "-d", fmt.Sprintf("+%d seconds", int(last.Seconds())), "+%Y%m%d%H%M%S")
	if err != nil {
		return err
	}
	until := strings.TrimSpace(string(b))
	if !clock.MatchString(until) {
		return errors.New("the old server's clock cannot be read")
	}
	rules := pauseRules(until)
	return p.rules(ctx, c, name, rules, rules)
}

// rules gives an account's web server rules, for visitors without and with encryption, or takes
// ours away. If the web server does not take them, they are taken away again.
func (p CPanel) rules(ctx context.Context, c Runner, name, plain, secure string) error {
	files := rulesFor(name)
	remove := func() error {
		return c.Run(ctx, Command{Argv: append([]string{"rm", "-f"}, files...)}, nil, nil)
	}
	if plain == "" {
		return errors.Join(remove(), p.webAgain(ctx, c))
	}
	if err := c.Run(ctx, Command{Argv: []string{"mkdir", "-p", path.Dir(files[0]), path.Dir(files[1])}}, nil, nil); err != nil {
		return err
	}
	for i, rules := range []string{plain, secure} {
		if err := c.Run(ctx, Command{Argv: []string{"tee", files[i] + ".new"}}, strings.NewReader(rules), &bounded{left: maxPassed + len(rules)}); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := c.Run(ctx, Command{Argv: []string{"mv", "-f", f + ".new", f}}, nil, nil); err != nil {
			return errors.Join(err, remove())
		}
	}
	if err := p.webAgain(ctx, c); err != nil {
		return errors.Join(fmt.Errorf("the old web server does not take the rules: %w", err), remove(), p.webAgain(ctx, c))
	}
	return nil
}

// webAgain has the web server read its settings again, and finish what is under way.
func (CPanel) webAgain(ctx context.Context, c Runner) error {
	if err := c.Run(ctx, Command{Argv: []string{scripts + "rebuildhttpdconf"}, Plain: true}, nil, &bounded{left: 1 << 20}); err != nil {
		return err
	}
	return c.Run(ctx, Command{Argv: []string{scripts + "restartsrv_httpd", "--graceful"}, Plain: true}, nil, &bounded{left: 1 << 20})
}

// StopJobs implements Panel. Each line of the account's crontab gets a mark before it, so
// that whoever looks at it there sees what happened, and can undo it.
func (CPanel) StopJobs(ctx context.Context, c Runner, name string) error {
	return crontab(ctx, c, name, func(line string) string {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, cpmove.JobMark) {
			return line
		}
		return cpmove.JobMark + line
	})
}

// StartJobs implements Panel. Only what StopJobs stopped runs again.
func (CPanel) StartJobs(ctx context.Context, c Runner, name string) error {
	return crontab(ctx, c, name, func(line string) string { return strings.TrimPrefix(line, cpmove.JobMark) })
}

func crontab(ctx context.Context, c Runner, name string, each func(string) string) error {
	if err := CheckAccount(name); err != nil {
		return err
	}
	out := &bounded{left: maxCron}
	err := c.Run(ctx, Command{Argv: []string{"crontab", "-u", name, "-l"}}, nil, out)
	var failed *FailedError
	if errors.As(err, &failed) && failed.Status == 1 && out.b.Len() == 0 && strings.Contains(strings.ToLower(failed.Said), "no crontab") {
		return nil
	}
	if err != nil {
		return err
	}
	before := out.b.String()
	lines := strings.Split(before, "\n")
	for i, l := range lines {
		lines[i] = each(l)
	}
	after := strings.Join(lines, "\n")
	if after == before {
		return nil
	}
	return c.Run(ctx, Command{Argv: []string{"crontab", "-u", name, "-"}}, strings.NewReader(after), nil)
}

// Led is how an old server leads visitors and mail of an account on.
type Led struct {
	// Web is LedByPanel, LedByRules, or empty for not at all.
	Web string
	// Mail are the domains whose mail is led on, with where it was led before, if that was
	// somewhere.
	Mail map[string]string
	// Problems are what could not be done, for people.
	Problems []string `json:",omitempty"`
}

// The ways in which visitors are led on: cPanel's own, and rules of ours for Apache.
const (
	LedByPanel = "panel"
	LedByRules = "rules"
)

// leadable reports whether an address can be the new server's. Tests have both on one.
func leadable(a netip.Addr) bool { return usable(a) || a.IsLoopback() }

// LeadWeb implements Panel. there says whether visitors get to the new server.
func (p CPanel) LeadWeb(ctx context.Context, c Runner, name string, to Here, pause time.Duration, there func(context.Context) error) (way string, err error) {
	if err := CheckAccount(name); err != nil {
		return "", err
	}
	if !leadable(to.Address) || to.HTTPS == 0 || to.HTTP == 0 {
		return "", errors.New("the new server's address is not valid")
	}
	if there == nil {
		plain, secure := leadRules(to)
		if err := p.rules(ctx, c, name, plain, secure); err != nil {
			return "", err
		}
		return LedByRules, nil
	}
	// The site stays paused until it is sure that visitors get to the new server. Otherwise
	// they would see the old one for some seconds, and write there.
	if err = p.call(ctx, c, []string{"set_service_proxy_backends", "username=" + name, "general=" + to.Address.String()}, "", nil); err == nil {
		if err = there(ctx); err == nil {
			if err = p.rules(ctx, c, name, "", ""); err == nil {
				return LedByPanel, nil
			}
		}
		if undo := p.call(ctx, c, []string{"unset_all_service_proxy_backends", "username=" + name}, "", nil); undo != nil {
			err = errors.Join(err, undo)
		}
	}
	if ctx.Err() == nil {
		first := err
		plain, secure := leadRules(to)
		if err = p.rules(ctx, c, name, plain, secure); err == nil {
			if err = there(ctx); err == nil {
				return LedByRules, nil
			}
		}
		err = fmt.Errorf("by cPanel's own way: %w; and by rules for Apache: %w", first, err)
	}
	// The site must not come back over there: somebody would write into it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	return "", errors.Join(err, p.Pause(ctx, c, name, pause))
}

// LeadMail implements Panel. It returns the domains that are led on.
func (p CPanel) LeadMail(ctx context.Context, c Runner, domains []string, to netip.Addr) (led map[string]string, problems []string, err error) {
	led = map[string]string{}
	if len(domains) > maxDomain || !leadable(to) {
		return led, nil, errors.New("there are too many domains, or no address to lead their mail to")
	}
	for _, d := range domains {
		if !domainName.MatchString(d) {
			return led, problems, fmt.Errorf("%q is no domain", d)
		}
		at, err := p.mailGoes(ctx, c, d, to)
		if err != nil {
			return led, problems, err
		}
		if at {
			led[d] = ""
			continue
		}
		err = p.call(ctx, c, []string{"set_manual_mx_redirects", "domain=" + d, "mx_host=" + to.String()}, "", nil)
		var no *saidNoError
		if err != nil && !errors.As(err, &no) {
			return led, problems, err
		}
		if err == nil {
			if at, err = p.mailGoes(ctx, c, d, to); err == nil && at {
				led[d] = ""
				continue
			}
			err = errors.Join(err, errors.New("mail still stays on the old server"), p.call(ctx, c, []string{"unset_manual_mx_redirects", "domain=" + d}, "", nil))
		}
		problems = append(problems, fmt.Sprintf("Mail for %s is not led on: %v.", d, strings.TrimSuffix(strings.ReplaceAll(err.Error(), "\n", "; "), ".")))
	}
	return led, problems, nil
}

// mailGoes reports whether the old mail server would send a domain's mail to an address.
// Exim says so without sending anything (https://www.exim.org/, option -bt).
func (CPanel) mailGoes(ctx context.Context, c Runner, domain string, to netip.Addr) (bool, error) {
	out := &bounded{left: 64 << 10}
	err := c.Run(ctx, Command{Argv: []string{"exim", "-bt", "postmaster@" + domain}}, nil, out)
	var failed *FailedError
	if err != nil && (!errors.As(err, &failed) || failed.Status < 0) {
		return false, err
	}
	return slices.ContainsFunc(strings.Fields(out.b.String()), func(w string) bool { return w == "["+to.String()+"]" }), nil
}

// Free implements Panel.
func (p CPanel) Free(ctx context.Context, c Runner, name string, led Led) error {
	if err := CheckAccount(name); err != nil {
		return err
	}
	var errs []error
	var no *saidNoError
	for d := range led.Mail {
		if !domainName.MatchString(d) {
			return fmt.Errorf("%q is no domain", d)
		}
		if err := p.call(ctx, c, []string{"unset_manual_mx_redirects", "domain=" + d}, "", nil); err != nil {
			errs = append(errs, err)
		}
	}
	if err := p.call(ctx, c, []string{"unset_all_service_proxy_backends", "username=" + name}, "", nil); err != nil && (led.Web == LedByPanel || !errors.As(err, &no)) {
		errs = append(errs, err)
	}
	return errors.Join(append(errs, p.rules(ctx, c, name, "", ""), p.StartJobs(ctx, c, name))...)
}
