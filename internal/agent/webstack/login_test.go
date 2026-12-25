// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeWordPress stands in for WordPress: two administrators, one of them
// with a second factor, and an editor.
const fakeWordPress = `<?php
function get_user_by($by, $login) {
    $users = ['ada' => 1, 'second factor' => 2, 'editor' => 3];
    return isset($users[$login]) ? (object) ['ID' => $users[$login], 'user_login' => $login] : false;
}
function user_can($user, $what) { return $what === 'manage_options' && $user->ID < 3; }
function wp_set_current_user($id, $login) {}
function wp_set_auth_cookie($id, $remember, $secure) { header('X-Cookie: ' . json_encode([$id, $remember, $secure])); }
function do_action($what, $login, $user) {
    if ($what === 'wp_login' && $user->ID === 2) { echo 'what is your code?'; exit; }
}
function admin_url() { return 'https://blog.example/wp-admin/'; }
function wp_safe_redirect($to) { header('Location: ' . $to, true, 302); }
`

// TestLoginPage runs the page with PHP, as the site's PHP-FPM does.
func TestLoginPage(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP is not installed")
	}
	home := t.TempDir()
	put := func(name, text string) string {
		t.Helper()
		name = filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	page := put("login.php", string(loginPage))
	put("sites/blog/public/wp-load.php", fakeWordPress)
	put("sites/plain/public/index.html", "")
	serve := func(site string) string {
		t.Helper()
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		cmd := exec.CommandContext(t.Context(), php, "-S", addr, "-t", filepath.Join(home, "sites", site, "public"), page) //nolint:gosec // PHP and this test's files
		cmd.Env = append(os.Environ(), "PHP_CLI_SERVER_WORKERS=4")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		for range 100 {
			if c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr); err == nil {
				_ = c.Close()
				return "http://" + addr + "/.innkeeper/login"
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("PHP's server does not start")
		return ""
	}
	blog, plain := serve("blog"), serve("plain")
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	type answer struct {
		StatusCode int
		Header     http.Header
	}
	ask := func(method, to string, form url.Values) (answer, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, to, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return answer{resp.StatusCode, resp.Header}, string(b)
	}
	n := 0
	ticket := func(login, site string, expires time.Time) string {
		n++
		sum := sha256.Sum256([]byte(fmt.Sprint(n)))
		tk := base64.RawURLEncoding.EncodeToString(sum[:])
		name := sha256.Sum256([]byte(tk))
		put(".innkeeper/wordpress-tickets/"+hex.EncodeToString(name[:]),
			fmt.Sprintf(`{"login":%q,"expires":%d,"root":%q}`, login, expires.Unix(), filepath.Join(home, "sites", site, "public")))
		return tk
	}
	soon := time.Now().Add(time.Minute)

	// The page that takes the ticket from the address: only its own script
	// may run, and no other site may show it in a frame.
	resp, body := ask(http.MethodGet, blog, nil)
	script := regexp.MustCompile(`(?s)<script>(.*)</script>`).FindStringSubmatch(body)
	if resp.StatusCode != http.StatusOK || script == nil {
		t.Fatalf("%d: %s", resp.StatusCode, body)
	}
	sum := sha256.Sum256([]byte(script[1]))
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy %q lacks %q", csp, want)
		}
	}
	if resp.Header.Get("Referrer-Policy") != "no-referrer" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", resp.Header)
	}

	good := ticket("ada", "blog", soon)
	resp, _ = ask(http.MethodPost, blog, url.Values{"ticket": {good}})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://blog.example/wp-admin/" || resp.Header.Get("X-Cookie") != "[1,false,true]" {
		t.Errorf("signing in: %d, %v", resp.StatusCode, resp.Header)
	}
	// A plugin that asks for a second factor comes first.
	if resp, body := ask(http.MethodPost, blog, url.Values{"ticket": {ticket("second factor", "blog", soon)}}); resp.StatusCode != http.StatusOK || body != "what is your code?" {
		t.Errorf("a second factor: %d, %s", resp.StatusCode, body)
	}

	// None of these signs anyone in, nor does a sign-in wait for later.
	for what, form := range map[string]url.Values{
		"used":              {"ticket": {good}},
		"late":              {"ticket": {ticket("ada", "blog", time.Now().Add(-time.Second))}},
		"another site's":    {"ticket": {ticket("ada", "plain", soon)}},
		"an editor":         {"ticket": {ticket("editor", "blog", soon)}},
		"nobody":            {"ticket": {ticket("mallory", "blog", soon)}},
		"made up":           {"ticket": {strings.Repeat("A", 43)}},
		"a path":            {"ticket": {"../../../../../../../../../../etc/passwd"}},
		"with a line break": {"ticket": {ticket("ada", "blog", soon) + "\n"}},
		"a list":            {"ticket[]": {ticket("ada", "blog", soon)}},
		"none":              {},
	} {
		if resp, body := ask(http.MethodPost, blog, form); resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Cookie") != "" || !strings.Contains(body, "panel again") {
			t.Errorf("%s: %d, %s", what, resp.StatusCode, body)
		}
	}
	// In the address, where logs would have it, a ticket does nothing.
	if resp, _ := ask(http.MethodGet, blog+"?ticket="+ticket("ada", "blog", soon), nil); resp.StatusCode != http.StatusOK || resp.Header.Get("X-Cookie") != "" {
		t.Errorf("in the address: %d", resp.StatusCode)
	}
	if resp, _ := ask(http.MethodPost, plain, url.Values{"ticket": {ticket("ada", "plain", soon)}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a site without WordPress: %d", resp.StatusCode)
	}

	// Of many requests with one ticket, one gets in.
	one := ticket("ada", "blog", soon)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() {
			resp, _ := ask(http.MethodPost, blog, url.Values{"ticket": {one}})
			codes[i] = resp.StatusCode
		})
	}
	wg.Wait()
	in := 0
	for _, c := range codes {
		if c == http.StatusFound {
			in++
		}
	}
	if in != 1 {
		t.Errorf("one ticket: %v", codes)
	}
}
