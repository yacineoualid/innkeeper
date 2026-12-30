// SPDX-License-Identifier: AGPL-3.0-only

package oldservertest

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

// What changes something on the made-up server is a program, and not a file with an answer.
// It is the test's own, or the one that made the server up: a script there starts it with
// programEnv, which has the folder of the made-up answers.
const programEnv = "IK_MADE_UP_SERVER"

func init() {
	dir := os.Getenv(programEnv)
	if dir == "" || len(os.Args) < 2 {
		return
	}
	err := (&program{dir: dir, root: filepath.Join(dir, "../../../..")}).run(os.Args[1], os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		syscall.Exit(1)
	}
	syscall.Exit(0)
}

// Web is how the made-up server's web server answers.
type Web struct {
	// Program is Apache; without it, there is none.
	Program string
	// HTTP and HTTPS are where it listens.
	HTTP, HTTPS string
	// Modules is the folder with its modules, and User whom it serves as.
	Modules, User string
	// More are lines for each site, such as for PHP. USER, DOMAIN and ROOT are filled in.
	More string `json:",omitempty"`
	// Port and PlainPort are where the new server answers, if that is not 443 and 80.
	Port, PlainPort int `json:",omitempty"`
	// NoProxy has cPanel's own way of leading on do nothing, although it says that it did.
	// OldPanel has cPanel not know it at all.
	NoProxy, OldPanel bool
}

// site is one of the made-up server's.
type site struct {
	User, Domain string
	Names        []string
	Root         string
}

type program struct{ dir, root string }

func (p *program) file(name string) string { return filepath.Join(p.dir, name) }

func (p *program) read(name string, v any) error {
	b, err := os.ReadFile(p.file(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (p *program) write(name string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(filepath.Dir(p.file(name)), 0o755), os.WriteFile(p.file(name), b, 0o644)) //nolint:gosec // nothing here is secret
}

func (p *program) run(name string, args []string) error {
	switch name {
	case "whmapi1":
		return p.whm(args)
	case "rebuildhttpdconf":
		return p.rebuild()
	case "restartsrv_httpd":
		return p.restart(slices.Contains(args, "--graceful"))
	case "exim":
		return p.exim(args)
	}
	return fmt.Errorf("%s: nobody made this up", name)
}

// madeZone is a zone, as the program keeps it: a record's line is its place in the list.
type madeZone struct {
	Serial  uint64
	Records []madeRecord
}

type madeRecord struct {
	Name string   `json:"dname"`
	TTL  int64    `json:"ttl"`
	Type string   `json:"record_type"`
	Data []string `json:"data"`
	Line *int     `json:"line_index,omitempty"`
	Gone bool     `json:"gone,omitempty"`
}

func answer(function string, data any) error {
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"metadata": map[string]any{"command": function, "reason": "OK", "result": 1, "version": 1}, "data": data})
}

func refuse(function, why string) error {
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"metadata": map[string]any{"command": function, "reason": why, "result": 0, "version": 1}})
}

// alone waits for others of these programs, as several accounts are changed at once.
func (p *program) alone() (done func(), err error) {
	f, err := os.OpenFile(p.file("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // a descriptor
		return nil, errors.Join(err, f.Close())
	}
	return func() { _ = f.Close() }, nil
}

func (p *program) whm(args []string) error {
	var function string
	is := map[string]string{}
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		switch {
		case strings.HasPrefix(a, "--"):
		case function == "":
			function = a
		case ok:
			if _, twice := is[k]; twice {
				return refuse(function, "it is not known what "+k+" twice means")
			}
			is[k] = v
		}
	}
	done, err := p.alone()
	if err != nil {
		return err
	}
	defer done()
	var web Web
	if err := p.read("web.json", &web); err != nil {
		return err
	}
	switch function {
	case "parse_dns_zone", "mass_edit_dns_zone":
		return p.zone(function, is)
	case "set_service_proxy_backends", "unset_all_service_proxy_backends":
		if web.OldPanel {
			return refuse(function, "Unknown app (“"+function+"”) requested")
		}
		proxies := map[string]string{}
		if err := p.read("proxies.json", &proxies); err != nil {
			return err
		}
		if function[0] == 's' {
			if ip := net.ParseIP(is["general"]); ip == nil {
				return refuse(function, "no backend")
			}
			proxies[is["username"]] = is["general"]
		} else {
			delete(proxies, is["username"])
		}
		if err := errors.Join(p.write("proxies.json", proxies), p.rebuild(), p.restart(false)); err != nil {
			return err
		}
		return answer(function, map[string]any{})
	case "set_manual_mx_redirects", "unset_manual_mx_redirects":
		if web.OldPanel {
			return refuse(function, "Unknown app (“"+function+"”) requested")
		}
		mx := map[string]string{}
		if err := p.read("manualmx.json", &mx); err != nil {
			return err
		}
		d := is["domain"]
		former := any(nil)
		if v, ok := mx[d]; ok {
			former = v
		}
		if delete(mx, d); function[0] == 's' {
			mx[d] = is["mx_host"]
		}
		if err := p.write("manualmx.json", mx); err != nil {
			return err
		}
		return answer(function, map[string]any{"payload": map[string]any{d: former}})
	}
	return refuse(function, "Unknown app requested.")
}

func (p *program) zone(function string, is map[string]string) error {
	name := is["zone"]
	z := madeZone{}
	if err := p.read("zones/"+name+".json", &z); err != nil {
		return err
	}
	if z.Serial == 0 {
		return refuse(function, "You do not have a DNS zone named “"+name+"”.")
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	if function == "parse_dns_zone" {
		out := []any{map[string]any{"line_index": 0, "type": "comment", "text_b64": b64("; cPanel first:11.130")}, map[string]any{"line_index": 1, "type": "control", "text_b64": b64("$TTL 14400")}}
		for i, r := range z.Records {
			if r.Gone {
				continue
			}
			data := []string{}
			for _, d := range r.Data {
				if r.Type == "SOA" && d == "SERIAL" {
					d = strconv.FormatUint(z.Serial, 10)
				}
				data = append(data, b64(d))
			}
			out = append(out, map[string]any{"line_index": i + 2, "type": "record", "dname_b64": b64(r.Name), "record_type": r.Type, "ttl": r.TTL, "data_b64": data})
		}
		return answer(function, map[string]any{"payload": out})
	}
	if is["serial"] != strconv.FormatUint(z.Serial, 10) {
		return refuse(function, fmt.Sprintf("The given serial number (%s) does not match the DNS zone’s serial number (%d).", is["serial"], z.Serial))
	}
	at := func(line int) *madeRecord {
		if i := line - 2; i >= 0 && i < len(z.Records) && !z.Records[i].Gone && z.Records[i].Type != "SOA" {
			return &z.Records[i]
		}
		return nil
	}
	for _, what := range []string{"add", "edit"} {
		if is[what] == "" {
			continue
		}
		var r madeRecord
		if err := json.Unmarshal([]byte(is[what]), &r); err != nil || r.Name == "" || r.Type == "" || len(r.Data) == 0 || (r.Line == nil) != (what == "add") {
			return refuse(function, "“"+what+"” is not valid")
		}
		if what == "add" {
			z.Records = append(z.Records, r)
			continue
		}
		old := at(*r.Line)
		if old == nil {
			return refuse(function, "there is no record in this line")
		}
		r.Line = nil
		*old = r
	}
	if is["remove"] != "" {
		n, err := strconv.Atoi(is["remove"])
		if err != nil || at(n) == nil {
			return refuse(function, "there is no record in this line")
		}
		at(n).Gone = true
	}
	z.Serial++
	if err := p.write("zones/"+name+".json", z); err != nil {
		return err
	}
	return answer(function, map[string]any{"new_serial": z.Serial})
}

// exim says where a mail would go, as -bt does.
func (p *program) exim(args []string) error {
	if len(args) != 2 || args[0] != "-bt" {
		return errors.New("exim: it sends nothing here")
	}
	mx := map[string]string{}
	if err := p.read("manualmx.json", &mx); err != nil {
		return err
	}
	_, domain, _ := strings.Cut(args[1], "@")
	if to := mx[domain]; to != "" {
		fmt.Printf("%s\n  router = manualmx, transport = remote_smtp\n  host %s [%s]\n", args[1], to, to)
		return nil
	}
	fmt.Printf("%s\n  router = virtual_user, transport = dovecot_virtual_delivery\n", args[1])
	return nil
}

// rebuild writes the settings of the web server, with the files that hosts can add.
func (p *program) rebuild() error {
	var web Web
	var sites []site
	proxies, suspended := map[string]string{}, []string{}
	if err := errors.Join(p.read("web.json", &web), p.read("sites.json", &sites), p.read("proxies.json", &proxies), p.read("suspended.json", &suspended)); err != nil {
		return err
	}
	if web.Program == "" {
		return nil
	}
	conf := filepath.Join(p.root, "etc/apache2/conf")
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("ServerRoot %q\nServerName old.example\nPidFile %q\nErrorLog %q\nListen %s\nListen %s\nUser %s\nGroup %s\nGracefulShutdownTimeout 30", conf, filepath.Join(conf, "pid"), filepath.Join(conf, "error.log"), web.HTTP, web.HTTPS, web.User, web.User)
	for _, m := range []string{"mpm_event", "unixd", "authz_core", "authz_host", "dir", "mime", "alias", "log_config", "env", "setenvif", "socache_shmcb", "ssl", "rewrite", "headers", "cgid", "proxy", "proxy_http", "proxy_fcgi"} {
		if file := filepath.Join(web.Modules, "mod_"+m+".so"); exists(file) {
			line("LoadModule %s_module %q", m, file)
		}
	}
	line("ScriptSock %q\nTypesConfig /etc/mime.types\nDirectoryIndex index.php index.html\nLogFormat \"%%h %%{Host}i %%r %%>s %%{User-agent}i\" short\nCustomLog %q short\n<Directory />\nRequire all granted\nAllowOverride None\n</Directory>", filepath.Join(conf, "cgisock"), filepath.Join(conf, "access.log"))
	// The page for suspended accounts, to which cPanel leads all of their visitors.
	page := filepath.Join(conf, "suspendedpage.html")
	if err := errors.Join(os.MkdirAll(conf, 0o755), os.WriteFile(page, []byte("<title>Account Suspended</title><h1>This Account has been suspended.</h1>\n"), 0o644)); err != nil { //nolint:gosec // as above
		return err
	}
	for _, s := range sites {
		for _, tls := range []bool{false, true} {
			listen, kind := web.HTTP, "std"
			if tls {
				listen, kind = web.HTTPS, "ssl"
			}
			line("<VirtualHost %s>\nServerName %s\nDocumentRoot %q", listen, s.Domain, filepath.Join(p.root, s.Root))
			if len(s.Names) > 0 {
				line("ServerAlias %s", strings.Join(s.Names, " "))
			}
			if tls {
				line("SSLEngine on\nSSLCertificateFile %q", p.file("certificates/"+s.Domain+".pem"))
			}
			line("%s", strings.NewReplacer("USER", s.User, "DOMAIN", s.Domain, "ROOT", filepath.Join(p.root, s.Root)).Replace(web.More))
			if slices.Contains(suspended, s.User) {
				line("Alias /cgi-sys/suspendedpage.cgi %q\nRedirectMatch ^/(?!cgi-sys/) /cgi-sys/suspendedpage.cgi\n</VirtualHost>", page)
				continue
			}
			if to := proxies[s.User]; to != "" && !web.NoProxy {
				at := "http://" + net.JoinHostPort(to, strconv.Itoa(cmp.Or(web.PlainPort, 80)))
				if tls {
					at = "https://" + net.JoinHostPort(to, strconv.Itoa(cmp.Or(web.Port, 443)))
				}
				line("RewriteEngine On\nSSLProxyEngine On\nSSLProxyVerify none\nSSLProxyCheckPeerName Off\nSSLProxyCheckPeerExpire Off\nProxyPreserveHost On\nAllowEncodedSlashes NoDecode\nProxyPass / %s/ nocanon retry=0", at)
			}
			line("IncludeOptional %q\n</VirtualHost>", filepath.Join(p.root, "etc/apache2/conf.d/userdata", kind, "2_4", s.User, "*.conf"))
		}
	}
	next := filepath.Join(conf, "httpd.conf.next")
	if err := errors.Join(os.MkdirAll(conf, 0o755), os.WriteFile(next, []byte(b.String()), 0o644)); err != nil { //nolint:gosec // as above
		return err
	}
	if out, err := exec.CommandContext(context.Background(), web.Program, "-t", "-f", next).CombinedOutput(); err != nil { //nolint:gosec // a test's own
		return fmt.Errorf("Configuration problem detected: %s", out) //nolint:staticcheck,revive // as the real one says it
	}
	return os.Rename(next, filepath.Join(conf, "httpd.conf"))
}

func exists(file string) bool { _, err := os.Stat(file); return err == nil }

func (p *program) restart(graceful bool) error {
	var web Web
	if err := p.read("web.json", &web); err != nil || web.Program == "" {
		return err
	}
	conf := filepath.Join(p.root, "etc/apache2/conf")
	do := "graceful" // the made-up server never cuts anybody off
	if !graceful && !exists(filepath.Join(conf, "pid")) {
		do = "start"
	}
	cmd := exec.CommandContext(context.Background(), web.Program, "-f", filepath.Join(conf, "httpd.conf"), "-k", do) //nolint:gosec // as above
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, programEnv+"=") }), "LANG=C")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// plantWeb writes what the program above works with.
func (w *World) plantWeb() error {
	p := &program{dir: w.at(answers), root: w.Dir}
	var sites []site
	errs, suspended := []error{}, []string{}
	for _, a := range w.Accounts {
		if a.Suspended {
			suspended = append(suspended, a.User)
		}
		add := func(domain, root string, more ...string) {
			names := append([]string{"www." + domain}, more...)
			sites = append(sites, site{User: a.User, Domain: domain, Names: names, Root: Home(a) + "/" + root})
			errs = append(errs, os.MkdirAll(w.at(answers+"/certificates"), 0o755), //nolint:gosec // nothing here is secret
				os.WriteFile(w.at(answers+"/certificates/"+domain+".pem"), []byte(cpmovetest.Certificate(append([]string{domain}, names...)...)), 0o600))
		}
		add(a.Domain, "public_html", a.Parked...)
		for _, d := range a.Addons {
			add(d, d)
		}
		for _, s := range a.Subs {
			add(s+"."+a.Domain, "public_html/"+s)
		}
		for _, d := range append(append([]string{a.Domain}, a.Addons...), a.Parked...) {
			if !exists(p.file("zones/" + d + ".json")) {
				errs = append(errs, p.write("zones/"+d+".json", zoneOf(d, w.ip(a))))
			}
		}
	}
	return errors.Join(append(errs, p.write("sites.json", sites), p.write("suspended.json", suspended), p.write("web.json", w.Web))...)
}

func (w *World) ip(a cpmovetest.Account) string {
	if ip, ok := w.Fields[a.User]["ip"].(string); ok {
		return ip
	}
	return cmp.Or(a.IP, cpmovetest.IP)
}

// zoneOf is a zone as cPanel makes them, with a record that somebody added.
func zoneOf(domain, ip string) madeZone {
	r := func(name, kind string, data ...string) madeRecord {
		return madeRecord{Name: name, TTL: 14400, Type: kind, Data: data}
	}
	d := domain + "."
	z := madeZone{Serial: 2026122901, Records: []madeRecord{
		{Name: d, TTL: 86400, Type: "SOA", Data: []string{"ns1.old.example.", "root.old.example.", "SERIAL", "3600", "1800", "1209600", "86400"}},
		{Name: d, TTL: 86400, Type: "NS", Data: []string{"ns1.old.example."}},
		{Name: d, TTL: 86400, Type: "NS", Data: []string{"ns2.old.example."}},
		r(d, "A", ip), r("www."+d, "CNAME", d), r("mail."+d, "CNAME", d), r(d, "MX", "0", d), r("ftp."+d, "A", ip), r("cpanel."+d, "A", ip), r("webmail."+d, "A", ip), r("autodiscover."+d, "A", ip),
		r(d, "TXT", "v=spf1 ip4:"+ip+" +a +mx ~all"), r("shop."+d, "A", "198.51.100.99"), r(d, "TXT", "somebody-verification=abc"),
	}}
	return z
}

// Zone returns the records of a zone as lines, for tests.
func (w *World) Zone(domain string) []string {
	z := madeZone{}
	p := &program{dir: w.at(answers)}
	if err := p.read("zones/"+domain+".json", &z); err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, r := range z.Records {
		if !r.Gone && r.Type != "SOA" {
			out = append(out, fmt.Sprintf("%s %d %s %s", strings.TrimSuffix(r.Name, "."), r.TTL, r.Type, strings.Join(r.Data, " ")))
		}
	}
	return out
}

// Redirected returns where the old server sends the mail of domains.
func (w *World) Redirected() []string {
	mx := map[string]string{}
	_ = (&program{dir: w.at(answers)}).read("manualmx.json", &mx)
	var out []string
	for _, d := range slices.Sorted(maps.Keys(mx)) {
		out = append(out, d+" "+mx[d])
	}
	return out
}

// Answer has whmapi1 give an answer to a function, whatever it is asked.
func (w *World) Answer(t testing.TB, function, answer string) {
	t.Helper()
	if err := os.WriteFile(w.at(answers+"/"+function+".json"), []byte(answer), 0o600); err != nil {
		t.Fatal(err)
	}
}
