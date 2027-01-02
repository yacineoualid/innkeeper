// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// phpOf finds PHP, and skips the test without it.
func phpOf(t *testing.T) string {
	t.Helper()
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP is not installed")
	}
	return php
}

// runPHP runs a program that is given as text, and returns what it prints.
func runPHP(t *testing.T, php, dir, body string, args ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "test.php")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), php, append([]string{"-d", "display_errors=1", "-d", "error_reporting=-1", file}, args...)...) //nolint:gosec // PHP and this test's file
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// TestChangeAddress changes texts as a WordPress has them, and what PHP keeps
// serialized, without making an object of anything.
func TestChangeAddress(t *testing.T) {
	php := phpOf(t)
	if err := os.WriteFile(filepath.Join(t.TempDir(), "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "address.php")
	if err := os.WriteFile(file, changeAddress, 0o600); err != nil {
		t.Fatal(err)
	}
	// Each text, and what becomes of it; empty if it stays.
	texts := [][2]string{
		{"https://shop.example/a", "https://new.example/a"},
		{"http://shop.example", "https://new.example"},
		{"HTTPS://Shop.Example/a", "https://new.example/a"},
		{`{"url":"https:\/\/shop.example\/a.jpg"}`, `{"url":"https:\/\/new.example\/a.jpg"}`},
		{`{"a":"{\"url\":\"https:\\\/\\\/shop.example\\\/a\"}"}`, `{"a":"{\"url\":\"https:\\\/\\\/new.example\\\/a\"}"}`},
		{`<img src="//shop.example/a.jpg">`, `<img src="//new.example/a.jpg">`},
		{`<img src="//www.shop.example/a.jpg">`, `<img src="//new.example/a.jpg">`},
		{"https://share.example/?u=https%3A%2F%2Fshop.example%2Fa", "https://share.example/?u=https%3A%2F%2Fnew.example%2Fa"},
		{"see https://shop.example.", "see https://new.example."},
		{"https://shop.example.au/a", ""},
		{"https://shop.example:8080/a", ""},
		{"https://shop.example-shop.de/a", ""},
		{"https://my.shop.example/a", ""},
		{"ada@shop.example, shop.example", ""},
		{"ftp://shop.example/a", ""},
		{"/home/ada/sites/shop/public/wp-content", "/home/ada/sites/shop-copy/public/wp-content"},
		{`\/home\/ada\/sites\/shop\/public\/x`, `\/home\/ada\/sites\/shop-copy\/public\/x`},
		{"/home/ada/sites/shop/public2/x", ""},
		{"/home/ada/sites/shop/public.old", ""},
		{"/srv/home/ada/sites/shop/public", ""},
		{"a:2: this is no array", ""},
		{"s:5: https://shop.example", "s:5: https://new.example"},
	}
	var in []string
	for _, x := range texts {
		in = append(in, x[0])
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const program = `<?php
require $argv[1];
$changes = innkeeper_changes(['shop.example', 'www.shop.example'], 'new.example', '/home/ada/sites/shop/public', '/home/ada/sites/shop-copy/public');
class Known { public $url = 'https://shop.example/known'; protected $p = 'https://shop.example/p'; private $q = ['https://shop.example/q']; }
$out = [];
foreach (json_decode($argv[2]) as $text) {
    $plain = innkeeper_change($text, $changes);
    // The same text inside of what plugins keep: arrays, objects, serialized twice.
    $value = ['a' => [1, 2.5, true, null, $text], $text => 'x', 'o' => (object) ['t' => $text], 'twice' => serialize(['in' => $text])];
    $value['self'] = &$value['a'];
    $want = ['a' => [1, 2.5, true, null, $plain], $plain => 'x', 'o' => (object) ['t' => $plain], 'twice' => serialize(['in' => $plain])];
    $want['self'] = &$want['a'];
    if (innkeeper_change(serialize($value), $changes) !== serialize($want)) {
        echo "serialized, $text becomes another: ", innkeeper_change(serialize($value), $changes), "\n";
    }
    $out[] = $plain;
}
$known = innkeeper_change(serialize(new Known()), $changes);
if (substr_count($known, 'new.example') !== 3 || !(unserialize($known) instanceof Known)) {
    echo "an object: $known\n";
}
// A class that nobody knows here, and one that writes itself.
$unknown = 'O:7:"Nowhere":1:{s:1:"u";s:20:"https://shop.example";}';
if (innkeeper_change($unknown, $changes) !== 'O:7:"Nowhere":1:{s:1:"u";s:19:"https://new.example";}') {
    echo 'an unknown class: ', innkeeper_change($unknown, $changes), "\n";
}
$own = 'a:2:{i:0;C:3:"Own":20:{https://shop.example}i:1;s:20:"https://shop.example";}';
if (innkeeper_change($own, $changes) !== 'a:2:{i:0;C:3:"Own":20:{https://shop.example}i:1;s:19:"https://new.example";}') {
    echo 'one of its own: ', innkeeper_change($own, $changes), "\n";
}
// Lengths are bytes, and what is broken already stays a text.
$wide = innkeeper_change(serialize(['ü https://shop.example ü']), $changes);
if (unserialize($wide) !== ['ü https://new.example ü']) {
    echo "letters of two bytes: $wide\n";
}
echo json_encode($out, JSON_UNESCAPED_SLASHES);
`
	out := runPHP(t, php, dir, program, file, string(b))
	var got []string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for i, x := range texts {
		want := x[1]
		if want == "" {
			want = x[0]
		}
		if got[i] != want {
			t.Errorf("%s became %s, want %s", x[0], got[i], want)
		}
	}
}

// fakeCopy is as much of WordPress and WooCommerce as the copy's hook uses.
const fakeCopy = `<?php
define('ABSPATH', $argv[2] . '/public/');
define('PHP_DAY', 86400);
$hooks = []; $removed = []; $options = json_decode($argv[3], true);
function add_filter($name, $do, $priority = 10, $args = 1) { $GLOBALS['hooks'][$name][] = [$do, $args]; }
function add_action($name, $do, $priority = 10, $args = 1) { add_filter($name, $do, $priority, $args); }
function remove_action($name, $do) { $GLOBALS['removed'][] = "$name $do"; }
function apply_filters($name, $value, ...$more) { foreach ($GLOBALS['hooks'][$name] ?? [] as [$do, $n]) { $value = $do(...array_slice([$value, ...$more], 0, $n)); } return $value; }
function do_action($name, ...$args) { foreach ($GLOBALS['hooks'][$name] ?? [] as [$do, $n]) { $do(...array_slice($args, 0, $n)); } }
function __return_true() { return true; }
function __return_false() { return false; }
function get_option($name) { $pre = apply_filters("pre_option_$name", false); return $pre !== false ? $pre : apply_filters("option_$name", $GLOBALS['options'][$name] ?? false); }
function wp_date($format, $at) { return gmdate('j F Y', $at); }
function determine_locale() { return getenv('LOCALE') ?: 'en_US'; }
function esc_html($s) { return htmlspecialchars($s); }
function wp_strip_all_tags($s) { return trim(strip_tags($s)); }
function wp_json_encode($v, $f = 0) { return json_encode($v, $f); }
class Way { public $id; public $enabled = 'yes'; public $method_title; public $title = ''; function __construct($id = 'acme', $title = 'Acme <b>Pay</b>') { $this->id = $id; $this->method_title = $title; } }
class WC_Gateway_Acme extends Way {}
class Shop { function payment_gateways() { return $this; } }
require $argv[1];
require $argv[1]; // twice does no harm
eval($argv[4]);
`

// TestCopyHook runs what holds a copy back.
func TestCopyHook(t *testing.T) {
	php := phpOf(t)
	site := t.TempDir()
	hook := filepath.Join(t.TempDir(), "copy.php")
	for name, body := range map[string][]byte{hook: copyHook, filepath.Join(filepath.Dir(hook), "payments.php"): copyPayments} {
		if err := os.WriteFile(name, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	options := `{"blog_public":"1","woocommerce_stripe_settings":{"testmode":"no","enabled":"yes"},"mollie-payments-for-woocommerce_test_mode_enabled":"no",
		"woocommerce-ppcp-data-common":{"sandbox_merchant":false},"multisafepay_testmode":"0","woocommerce_payplug_settings":{"mode":1},"date_format":"j F Y"}`
	run := func(do string) string {
		t.Helper()
		return runPHP(t, php, site, fakeCopy, hook, site, options, do)
	}
	// Anywhere else, such as in the live site, it does nothing.
	if got := run(`echo count($hooks), class_exists('Innkeeper_Copy') ? 'copy' : '', function_exists('wp_mail') ? 'mail' : '', get_option('blog_public');`); got != "01" {
		t.Errorf("in a site that is no copy: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(site, ".innkeeper-copy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, ".innkeeper-copy", "about.json"), []byte(`{"of":"shop","address":"shop.example","made":1798900000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ do, want string }{
		"search engines": {`echo get_option('blog_public');`, "0"},
		"jobs": {
			`echo json_encode([DISABLE_WP_CRON, $removed, apply_filters('action_scheduler_allow_async_request_runner', true),
			apply_filters('action_scheduler_queue_runner_concurrent_batches', 5), apply_filters('woocommerce_webhook_should_deliver', true), apply_filters('woocommerce_subscriptions_is_duplicate_site', false)]);`,
			`[true,["init wp_cron"],false,0,false,true]`,
		},
		"payments": {`echo get_option('woocommerce_stripe_settings')['testmode'], get_option('woocommerce_stripe_settings')['enabled'], get_option('mollie-payments-for-woocommerce_test_mode_enabled'),
			json_encode(get_option('woocommerce-ppcp-data-common')), get_option('multisafepay_testmode'), json_encode(get_option('woocommerce_payplug_settings')), json_encode(get_option('woocommerce_kco_settings')),
			WCPAY_DEV_MODE, WC_SQUARE_SANDBOX, EDD_TEST_MODE;`, `yesyesyes{"sandbox_merchant":true}1{"mode":0}false111`},
		"ways to pay": {`function WC() { return new Shop; }
			$all = apply_filters('woocommerce_payment_gateways', ['WC_Gateway_Acme', new Way('stripe'), new Way('stripe_klarna'), new Way('cod'), new Way('ppcp-gateway'), new Way('stripey', 'Stripey'), 'Nowhere']);
			echo implode(',', array_map(function ($g) { return $g->id; }, $all));`, "stripe,stripe_klarna,cod,ppcp-gateway"},
		"one that is let in": {`define('INNKEEPER_COPY_PAYMENTS', 'other, acme');
			echo count(apply_filters('woocommerce_payment_gateways', ['WC_Gateway_Acme', new Way('stripey')]));`, "1"},
		"the words on a page":   {`do_action('wp_footer');`, "This is a copy of shop.example, made on 2 January 2027.</div>"},
		"in German":             {`putenv('LOCALE=de_DE'); do_action('wp_footer');`, "Dies ist eine Kopie von shop.example, gemacht am 2 January 2027.</div>"},
		"in the administration": {`do_action('admin_notices');`, "What you change here does not change the live site."},
		"signing in":            {`echo apply_filters('login_message', 'x');`, "made on 2 January 2027.</p>x"},
		"its programs know":     {`echo getenv('INNKEEPER_COPY');`, filepath.Join(site, ".innkeeper-copy")},
	} {
		part := slices.Contains([]string{"the words on a page", "in German", "in the administration", "signing in"}, name)
		if got := run(tc.do); !part && got != tc.want || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s\nwant %s", name, got, tc.want)
		}
	}
	if got := run(`function WC() { return new class { function payment_gateways() { return new class { function payment_gateways() { return $GLOBALS['all']; } }; } }; }
		$all = apply_filters('woocommerce_payment_gateways', ['WC_Gateway_Acme', new Way('stripe'), new Way('stripe_klarna'), new Way('cod')]); echo json_encode(Innkeeper_Copy::report());`); got != `{"payments_in_test":["Stripe"],"payments_held":["Acme Pay"]}` {
		t.Errorf("the report: %s", got)
	}
	// A page that somebody asks for to run the jobs ends at once.
	if got := runPHP(t, php, site, strings.Replace(fakeCopy, "<?php\n", "<?php\ndefine('DOING_CRON', true);\n", 1), hook, site, options, `echo 'runs';`); got != "" {
		t.Errorf("wp-cron.php: %s", got)
	}

	// Mail is kept, and the site hears that all went well.
	if got := run(`add_action('wp_mail_succeeded', function ($m) { echo $m['subject']; });
		var_dump(wp_mail('bob@example.net, Eve <eve@example.net>', 'Your order', "<html><head><style>p{}</style></head><p>Hello&nbsp;<b>Bob</b></p><a class=x href='https://shop.example/?a=1&amp;b=2'>Pay</a><script>x</script>",
			"Content-Type: text/html; charset=UTF-8\r\nFrom: Shop <shop@shop.example>\r\nBcc: boss@shop.example", ['/tmp/bill.pdf']));
		wp_mail(['x@example.net'], 'Second', "plain <b>\nline");`); got != "Your orderbool(true)\nSecond" {
		t.Errorf("sending: %q", got)
	}
	files, err := filepath.Glob(filepath.Join(site, ".innkeeper-copy", "mail", "*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("%q, %v", files, err)
	}
	type mail struct {
		From, Subject, Text string
		To, Attachments     []string
		At                  int64
	}
	var mails []mail
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // this test's
		if err != nil {
			t.Fatal(err)
		}
		var m mail
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		mails = append(mails, m)
	}
	slices.SortFunc(mails, func(a, b mail) int { return strings.Compare(b.Subject, a.Subject) })
	m := mails[0]
	if m.From != "Shop <shop@shop.example>" || !slices.Equal(m.To, []string{"bob@example.net", "Eve <eve@example.net>", "boss@shop.example"}) || m.At == 0 ||
		m.Text != "Hello\u00a0Bob\nPay (https://shop.example/?a=1&b=2)" || !slices.Equal(m.Attachments, []string{"bill.pdf"}) {
		t.Errorf("%+v", m)
	}
	if mails[1].Text != "plain <b>\nline" {
		t.Errorf("%+v", mails[1])
	}
	// Only the last are kept.
	run(`for ($i = 0; $i < 210; $i++) { wp_mail('a@example.net', "n$i", 'x'); }`)
	if files, _ := filepath.Glob(filepath.Join(site, ".innkeeper-copy", "mail", "*")); len(files) != 200 {
		t.Errorf("%d mails are kept", len(files))
	}
}

// TestCopyPlugin: the plugin loads the hook from where the agent writes it.
func TestCopyPlugin(t *testing.T) {
	if !strings.Contains(CopyPlugin, "require '"+WordPressFolder+"/copy.php'") || wordPressFiles()["copy.php"] == nil || PageCacheHook != WordPressFolder+"/page-cache.php" {
		t.Error("the plugin looks elsewhere")
	}
}

// TestCopyChangesSort looks at what belongs together, and at what is left out. The
// comparing itself needs two databases: the server checks do it.
func TestCopyChangesSort(t *testing.T) {
	php := phpOf(t)
	dir := t.TempDir()
	for name, body := range wordPressFiles() {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const program = `<?php
require $argv[1] . '/copy-changes.php';
$class = new ReflectionClass('Innkeeper_Changes');
$unit = $class->getMethod('unitOfFile');
if (PHP_VERSION_ID < 80100) { $unit->setAccessible(true); }
$out = [];
foreach (json_decode($argv[2], true) as [$what, $name]) {
    switch ($what) {
        case 'file': $out[] = preg_match($class->getConstant('NO_FILE'), $name) ? 'left out' : $unit->invoke(null, $name)[0]; break;
        case 'option': $out[] = preg_match($class->getConstant('NO_OPTION'), $name) ? 'left out' : (preg_match($class->getConstant('LOOK'), $name) ? 'look' : 'settings'); break;
        case 'table': $out[] = preg_match((new ReflectionClass('Innkeeper_Site_Rows'))->getConstant('NOT'), $name) ? 'left out' : 'compared'; break;
    }
}
echo json_encode($out);
`
	cases := [][3]string{
		{"file", "wp-content/plugins/woocommerce/a/b.php", "plugin:woocommerce"},
		{"file", "wp-content/plugins/hello.php", "plugin:hello"},
		{"file", "wp-content/plugins/index.php", "plugin:index"},
		{"file", "wp-content/themes/acme/style.css", "theme:acme"},
		{"file", "wp-content/uploads/2027/01/a.jpg", "pictures"},
		{"file", "wp-content/languages/de_DE.mo", "translations"},
		{"file", "wp-content/mu-plugins/mine.php", "files:wp-content/mu-plugins"},
		{"file", "wp-content/fonts/a.woff2", "files:wp-content/fonts"},
		{"file", "wp-admin/index.php", "core"},
		{"file", "wp-login.php", "core"},
		{"file", "readme.html", "core"},
		{"file", "landing/index.html", "files:landing"},
		{"file", "robots.txt", "files:robots.txt"},
		{"file", "wp-config.php", "left out"},
		{"file", ".htaccess", "left out"},
		{"file", ".htaccess-live", "left out"},
		{"file", "wp-content/object-cache.php", "left out"},
		{"file", "wp-content/cache/a/b.html", "left out"},
		{"file", "wp-content/mu-plugins/innkeeper-copy.php", "left out"},
		{"file", "wp-content/uploads/wc-logs/a.txt", "left out"},
		{"file", "wp-content/plugins/acme/cache/a.php", "plugin:acme"},
		{"option", "theme_mods_acme", "look"},
		{"option", "blogname", "look"},
		{"option", "widget_block", "look"},
		{"option", "woocommerce_shop_page_id", "look"},
		{"option", "acme_colour", "settings"},
		{"option", "woocommerce_currency", "settings"},
		{"option", "woocommerce_stripe_settings", "settings"},
		{"option", "siteurl", "left out"},
		{"option", "blog_public", "left out"},
		{"option", "active_plugins", "left out"},
		{"option", "cron", "left out"},
		{"option", "_transient_x", "left out"},
		{"option", "_site_transient_update_plugins", "left out"},
		// A plugin that was updated changes the live site's tables itself, if it believes
		// that it has not done so yet.
		{"option", "woocommerce_db_version", "left out"},
		{"option", "acme_version", "left out"},
		{"option", "db_version", "left out"},
		{"option", "acme_license_key", "left out"},
		{"table", "posts", "compared"},
		{"table", "term_relationships", "compared"},
		{"table", "woocommerce_tax_rates", "compared"},
		{"table", "acme_things", "compared"},
		{"table", "comments", "left out"},
		{"table", "users", "left out"},
		{"table", "wc_orders", "left out"},
		{"table", "wc_orders_meta", "left out"},
		{"table", "woocommerce_order_items", "left out"},
		{"table", "woocommerce_sessions", "left out"},
		{"table", "actionscheduler_actions", "left out"},
		{"table", "acme_log", "left out"},
	}
	in := make([][2]string, len(cases))
	for i, c := range cases {
		in[i] = [2]string{c[0], c[1]}
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if out := runPHP(t, php, dir, program, dir, string(b)); json.Unmarshal([]byte(out), &got) != nil || len(got) != len(cases) {
		t.Fatal(out)
	}
	for i, c := range cases {
		if got[i] != c[2] {
			t.Errorf("the %s %s: %s, want %s", c[0], c[1], got[i], c[2])
		}
	}
}
