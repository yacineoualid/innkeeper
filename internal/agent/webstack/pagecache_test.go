// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeHooks is as much of WordPress as the page cache's hook uses.
const fakeHooks = `<?php
define('ABSPATH', __DIR__ . '/');
class WP_Post { public $post_type = 'post'; public $post_status = 'publish'; }
class WP_Comment { public $comment_post_ID = 7; public $comment_approved = '1'; }
$hooks = [];
function add_action($name, $do, $priority = 10, $args = 1) { $GLOBALS['hooks'][$name][] = [$do, $args]; }
function do_action($name, ...$args) { foreach ($GLOBALS['hooks'][$name] ?? [] as [$do, $n]) { $do(...array_slice($args, 0, $n)); } }
function get_permalink($id) { return $GLOBALS['link'] ?? 'https://blog.example/2026/hello-' . $id . '/'; }
function home_url($path = '') { return 'https://blog.example' . $path; }
function wp_parse_url($url, $part) { return parse_url($url, $part); }
function get_comment($id) { return new WP_Comment(); }
function nocache_headers() { echo 'not to be kept'; }
require $argv[1];
require $argv[1]; // twice does no harm
$post = new WP_Post();
$menu = new WP_Post(); $menu->post_type = 'nav_menu_item';
$revision = new WP_Post(); $revision->post_type = 'revision';
$comment = new WP_Comment();
$spam = new WP_Comment(); $spam->comment_approved = 'spam';
eval($argv[2]);
do_action('shutdown');
do_action('shutdown'); // once is enough
`

// TestPageCacheHook runs the hook with PHP, and looks at what it tells the edge.
func TestPageCacheHook(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP is not installed")
	}
	var mu sync.Mutex
	var told []string
	edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		told = append(told, r.Method+" "+r.Host+r.URL.Path+" "+strings.ReplaceAll(string(b), "\n", " "))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer edge.Close()
	dir := t.TempDir()
	hook := filepath.Join(dir, "page-cache.php")
	body := strings.Replace(string(pageCacheHook), "tls://127.0.0.1:443", "tls://"+edge.Listener.Addr().String(), 1)
	for name, text := range map[string]string{hook: body, filepath.Join(dir, "wordpress.php"): fakeHooks} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const all = "POST blog.example/.innkeeper/cache "
	const page = "POST blog.example/.innkeeper/cache /2026/hello-7/ /"
	for name, tc := range map[string]struct {
		do   string
		want []string
	}{
		"nothing":                         {"", nil},
		"a post is published":             {"do_action('transition_post_status', 'publish', 'draft', $post);", []string{all}},
		"a published post is changed":     {"do_action('transition_post_status', 'publish', 'publish', $post);", []string{all}},
		"a post is taken away":            {"do_action('transition_post_status', 'trash', 'publish', $post);", []string{all}},
		"a draft is saved":                {"do_action('transition_post_status', 'draft', 'draft', $post);", nil},
		"a revision is kept":              {"do_action('transition_post_status', 'inherit', 'publish', $revision);", nil},
		"a menu is changed":               {"do_action('transition_post_status', 'publish', 'publish', $menu);", []string{all}},
		"a post is deleted for good":      {"do_action('deleted_post', 7, $post);", []string{all}},
		"a comment is approved":           {"do_action('transition_comment_status', 'approved', 'unapproved', $comment);", []string{page}},
		"a comment is taken away":         {"do_action('transition_comment_status', 'spam', 'approved', $comment);", []string{page}},
		"a comment is held back":          {"do_action('transition_comment_status', 'spam', 'unapproved', $comment);", nil},
		"a comment is there at once":      {"do_action('wp_insert_comment', 1, $comment);", []string{page}},
		"spam comes":                      {"do_action('wp_insert_comment', 1, $spam);", nil},
		"a comment is changed":            {"do_action('edit_comment', 1);", []string{page}},
		"a comment, without names":        {"$link = 'https://blog.example/?p=7'; do_action('edit_comment', 1);", []string{all}},
		"a comment, then a post":          {"do_action('edit_comment', 1); do_action('transition_post_status', 'publish', 'draft', $post);", []string{all}},
		"the name of the site":            {"do_action('updated_option', 'blogname', 'a', 'b');", []string{all}},
		"a widget":                        {"do_action('updated_option', 'widget_text', [], []);", []string{all}},
		"what WordPress notes for itself": {"do_action('updated_option', '_transient_x', 1, 2); do_action('updated_option', 'cron', [], []);", nil},
		"another theme":                   {"do_action('switch_theme', 'x');", []string{all}},
		"a product is sold":               {"do_action('woocommerce_update_product', 7);", []string{page}},
		"somebody's own program":          {"do_action('innkeeper_empty_page_cache');", []string{all}},
		"many comments":                   {"for ($i = 0; $i < 60; $i++) { $comment->comment_post_ID = $i + 1; do_action('wp_insert_comment', 1, $comment); }", []string{all}},
	} {
		mu.Lock()
		told = nil
		mu.Unlock()
		out, err := exec.CommandContext(t.Context(), php, "-d", "display_errors=1", "-d", "error_reporting=-1", filepath.Join(dir, "wordpress.php"), hook, tc.do).CombinedOutput() //nolint:gosec // PHP and this test's files
		if err != nil || len(out) != 0 {
			t.Errorf("%s: %v %s", name, err, out)
		}
		mu.Lock()
		if !slices.Equal(told, tc.want) {
			t.Errorf("%s: told %q, want %q", name, told, tc.want)
		}
		mu.Unlock()
	}

	// A plugin says that a page is for one visitor.
	for do, want := range map[string]string{
		"do_action('template_redirect');":                                  "",
		"define('DONOTCACHEPAGE', true); do_action('template_redirect');":  "not to be kept",
		"define('DONOTCACHEPAGE', false); do_action('template_redirect');": "",
	} {
		out, err := exec.CommandContext(t.Context(), php, filepath.Join(dir, "wordpress.php"), hook, do).CombinedOutput() //nolint:gosec // as above
		if err != nil || string(out) != want {
			t.Errorf("%s: %v %q, want %q", do, err, out, want)
		}
	}

	// Without an edge, nothing happens, and soon.
	edge.Close()
	if out, err := exec.CommandContext(t.Context(), php, "-d", "display_errors=1", filepath.Join(dir, "wordpress.php"), hook, "do_action('switch_theme', 'x');").CombinedOutput(); err != nil || len(out) != 0 { //nolint:gosec // as above
		t.Errorf("without an edge: %v %s", err, out)
	}
	// The plugin loads the hook, and does nothing where there is none.
	plugin := filepath.Join(dir, "plugin.php")
	if err := os.WriteFile(plugin, []byte(PageCachePlugin), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), php, "-d", "display_errors=1", plugin).CombinedOutput(); err != nil || len(out) != 0 { //nolint:gosec // as above
		t.Errorf("the plugin alone: %v %s", err, out)
	}
}
