// SPDX-License-Identifier: AGPL-3.0-only

package oldserver_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

// switching is an old server with a real Apache, and a new one.
type switching struct {
	t      *testing.T
	w      *oldservertest.World
	server *oldservertest.Server
	conn   *oldserver.Conn
	to     oldserver.Here
}

func newSwitching(t *testing.T, web oldservertest.Web) *switching {
	t.Helper()
	s := &switching{t: t}
	shop := cpmovetest.Account{
		User: "shop", Domain: "shop.example", Addons: []string{"second.example"}, Subs: []string{"blog"}, Owner: "root", PHP: "ea-php82", Contact: "x@else.example",
	}
	other := cpmovetest.Account{User: "other", Domain: "other.example", Owner: "root", PHP: "ea-php82", Contact: "x@else.example"}
	new := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == oldserver.HerePath {
			_, _ = io.WriteString(w, "here")
			return
		}
		_, _ = fmt.Fprintf(w, "the new server: %s %s %s for %s, encrypted: %t", r.Method, r.Host, r.RequestURI, r.Header.Get("X-Forwarded-For"), r.TLS != nil)
	})
	secure, plain := httptest.NewTLSServer(new), httptest.NewServer(new)
	t.Cleanup(secure.Close)
	t.Cleanup(plain.Close)
	at443, at80 := netip.MustParseAddrPort(secure.Listener.Addr().String()), netip.MustParseAddrPort(plain.Listener.Addr().String())
	s.to = oldserver.Here{Address: at443.Addr(), HTTPS: at443.Port(), HTTP: at80.Port()}
	web.Port, web.PlainPort = int(at443.Port()), int(at80.Port())
	s.w = &oldservertest.World{Dir: t.TempDir(), Accounts: []cpmovetest.Account{shop, other}, Web: web}
	s.w.Apache(t)
	if err := s.w.Plant(); err != nil {
		t.Fatal(err)
	}
	s.server = oldservertest.Serve(t, s.w)
	s.w.StartWeb(t)
	at, private := meet(t, s.server)
	c, err := s.server.Reacher().Connect(t.Context(), at, private)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s.conn = c
	return s
}

// visit asks the old server for a page, as a visitor does.
func (s *switching) visit(address string) (int, string) {
	s.t.Helper()
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, network, at string) (net.Conn, error) { //nolint:gosec // made-up certificates
		to := s.w.Web.HTTPS
		if strings.HasSuffix(at, ":80") {
			to = s.w.Web.HTTP
		}
		return (&net.Dialer{}).DialContext(ctx, network, to)
	}}
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodGet, address, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

// sees waits until a visitor sees something: Apache takes a moment.
func (s *switching) sees(address, what string) {
	s.t.Helper()
	var status int
	var body string
	for range 100 {
		if status, body = s.visit(address); strings.Contains(fmt.Sprintf("%d %s", status, body), what) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Errorf("%s: %d %.300s, not %q", address, status, body, what)
}

// there is what the caller of LeadWeb looks with.
func (s *switching) there(context.Context) error {
	var body string
	for range 20 {
		//nolint:contextcheck // a visitor has the test's own
		if _, body = s.visit("https://shop.example" + oldserver.HerePath + "?n=1"); body == "here" {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("visitors do not get to the new server")
}

// allSites are the account's, with what is on their first page.
var allSites = map[string]string{
	"shop.example": "<h1>shop.example</h1>", "www.shop.example": "<h1>shop.example</h1>", "second.example": "<h1>secondexample.shop.example</h1>", "blog.shop.example": "<h1>blog.shop.example</h1>",
}

const theOldShop, somebodyElse = "<h1>shop.example</h1>", "<h1>other.example</h1>"

func TestPause(t *testing.T) {
	s, p := newSwitching(t, oldservertest.Web{}), oldserver.CPanel{}
	for host, text := range allSites {
		s.sees("https://"+host+"/", text)
		s.sees("http://"+host+"/", text)
	}
	if err := p.Pause(t.Context(), s.conn, "shop", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for host := range allSites {
		s.sees("https://"+host+"/any?x=1", "503 <!doctype html><html lang='en'>"+oldserver.PausedMark)
		s.sees("http://"+host+"/", "503 ")
	}
	s.sees("https://shop.example"+oldserver.HerePath, "404 ")
	s.sees("https://other.example/", somebodyElse)
	// It can be made longer.
	if err := p.Pause(t.Context(), s.conn, "shop", 8*time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(began.Add(6 * time.Second)))
	s.sees("https://shop.example/", "503 ")
	// And it ends by itself.
	time.Sleep(time.Until(began.Add(10 * time.Second)))
	if status, body := s.visit("https://shop.example/"); status != 200 || !strings.Contains(body, theOldShop) {
		t.Errorf("after the pause: %d %s", status, body)
	}
	if err := p.Free(t.Context(), s.conn, "shop", oldserver.Led{}); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.w.Dir, "etc/apache2/conf.d/userdata/*/2_4/*/*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
	for _, bad := range []string{"", "root", "../x", "a b", "shop\nx"} {
		if err := p.Pause(t.Context(), s.conn, bad, time.Minute); err == nil {
			t.Errorf("%q was paused", bad)
		}
	}
}

// If Apache does not take the rules, they do not stay there: with its next start, there would
// be no site at all any more.
func TestPauseRefused(t *testing.T) {
	s := newSwitching(t, oldservertest.Web{})
	s.server.Refuse(func(command string) bool { return strings.Contains(command, "restartsrv_httpd") })
	if err := (oldserver.CPanel{}).Pause(t.Context(), s.conn, "shop", time.Minute); err == nil || !strings.Contains(err.Error(), "does not take the rules") {
		t.Errorf("it says %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.w.Dir, "etc/apache2/conf.d/userdata/*/2_4/*/*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

func TestLeadWeb(t *testing.T) {
	for _, c := range []struct {
		name, way string
		web       oldservertest.Web
	}{
		{"by cPanel", oldserver.LedByPanel, oldservertest.Web{}},
		{"cPanel says yes and does nothing", oldserver.LedByRules, oldservertest.Web{NoProxy: true}},
		{"cPanel does not know how", oldserver.LedByRules, oldservertest.Web{OldPanel: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := newSwitching(t, c.web), oldserver.CPanel{}
			if err := p.Pause(t.Context(), s.conn, "shop", time.Hour); err != nil {
				t.Fatal(err)
			}
			s.sees("https://shop.example/", "503 ")
			// Whoever looks meanwhile never sees the old site again.
			over, old := make(chan struct{}), make(chan int)
			go func() {
				n := 0
				for {
					select {
					case <-over:
						old <- n
						return
					default:
						if _, body := s.visit("https://shop.example/"); strings.Contains(body, theOldShop) {
							n++
						}
					}
				}
			}()
			way, err := p.LeadWeb(t.Context(), s.conn, "shop", s.to, time.Hour, s.there)
			if err != nil || way != c.way {
				t.Fatalf("%q, %v", way, err)
			}
			for host := range allSites {
				s.sees("https://"+host+"/a%2Fb/?x=%20", "200 the new server: GET "+host+" /a%2Fb/?x=%20 for 127.0.0.1, encrypted: true")
				s.sees("http://"+host+"/", "200 the new server: GET "+host+" / for 127.0.0.1, encrypted: false")
			}
			close(over)
			if n := <-old; n > 0 {
				t.Errorf("the old site was seen %d times", n)
			}
			s.sees("https://other.example/", somebodyElse)
			if err := p.Free(t.Context(), s.conn, "shop", oldserver.Led{Web: way}); err != nil {
				t.Fatal(err)
			}
			for host, text := range allSites {
				s.sees("https://"+host+"/", text)
			}
		})
	}
	t.Run("not at all", func(t *testing.T) {
		s, p := newSwitching(t, oldservertest.Web{OldPanel: true}), oldserver.CPanel{}
		if err := p.Pause(t.Context(), s.conn, "shop", time.Minute); err != nil {
			t.Fatal(err)
		}
		way, err := p.LeadWeb(t.Context(), s.conn, "shop", s.to, time.Hour, func(context.Context) error { return errors.New("nobody gets there") })
		if err == nil || way != "" || !strings.Contains(err.Error(), "nobody gets there") {
			t.Errorf("%q, %v", way, err)
		}
		s.sees("https://shop.example/", "503 ")
	})
}

func TestLeadMail(t *testing.T) {
	to := netip.MustParseAddr("203.0.113.5")
	s, p := newSwitching(t, oldservertest.Web{}), oldserver.CPanel{}
	led, problems, err := p.LeadMail(t.Context(), s.conn, []string{"shop.example", "second.example"}, to)
	if err != nil || len(problems) > 0 || len(led) != 2 {
		t.Fatalf("%v %v %v", led, problems, err)
	}
	if got := s.w.Redirected(); !slices.Equal(got, []string{"second.example 203.0.113.5", "shop.example 203.0.113.5"}) {
		t.Errorf("%v", got)
	}
	// Again, it asks Exim alone.
	n := len(s.server.Commands())
	if _, _, err := p.LeadMail(t.Context(), s.conn, []string{"shop.example"}, to); err != nil || len(s.server.Commands()) != n+1 {
		t.Errorf("%v, %d commands", err, len(s.server.Commands())-n)
	}
	if err := p.Free(t.Context(), s.conn, "shop", oldserver.Led{Mail: led}); err != nil {
		t.Fatal(err)
	}
	if got := s.w.Redirected(); len(got) > 0 {
		t.Errorf("%v", got)
	}
	s = newSwitching(t, oldservertest.Web{OldPanel: true})
	led, problems, err = p.LeadMail(t.Context(), s.conn, []string{"shop.example"}, to)
	if err != nil || len(led) > 0 || len(problems) != 1 || !strings.Contains(problems[0], "Mail for shop.example is not led on: cPanel says: Unknown app") {
		t.Errorf("%v %q %v", led, problems, err)
	}
}

func TestJobs(t *testing.T) {
	p := newPacking(t, carla())
	file, c := filepath.Join(p.w.Dir, "var/spool/cron/carla"), oldserver.CPanel{}
	if err := errors.Join(c.StopJobs(t.Context(), p.conn, "carla"), c.StartJobs(t.Context(), p.conn, "carla")); err != nil {
		t.Fatalf("without a crontab: %v", err)
	}
	const jobs = "MAILTO=carla@else.example\n# nightly\n\n0 3 * * * php a.php \"it's\"\n"
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(jobs), 0o600)); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	for range 2 { // the second time, there is nothing to do
		if err := c.StopJobs(t.Context(), p.conn, "carla"); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(file) //nolint:gosec // as above
		if err != nil || string(b) != "#innkeeper# MAILTO=carla@else.example\n#innkeeper# # nightly\n\n#innkeeper# 0 3 * * * php a.php \"it's\"\n" {
			t.Fatalf("%v %q", err, b)
		}
	}
	// The last copy has the jobs as they were.
	to, err := p.pack("carla")
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := oldserver.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	m, contents, err := a.ReadAll(cpmove.Limits{})
	if err != nil || m.CronJobs != 1 || contents.Cron != jobs {
		t.Errorf("%v: %d jobs, %q", err, m.CronJobs, contents.Cron)
	}
	if err := c.StartJobs(t.Context(), p.conn, "carla"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != jobs { //nolint:gosec // as above
		t.Errorf("%v %q", err, b)
	}
}
