// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSigns(t *testing.T) {
	for _, c := range []struct {
		what, name, in string
		want           []Sign
	}{
		// What intruders leave behind.
		{"the shortest", "a.php", `<?php eval($_POST["x"]);`, []Sign{RunsRequest}},
		{"with a comment in between", "a.php", `<?php @eval/* */( /**/ $_REQUEST ['x'] );`, []Sign{RunsRequest}},
		{"in capitals, and as a whole name", "a.php", `<?PHP \EVAL($_COOKIE[0]);`, []Sign{RunsRequest}},
		{"a command", "a.php", `<?=system($_GET['c'])?>`, []Sign{RunsRequest}},
		{"a command in backticks", "a.php", "<?php echo `$_GET[c]`;", []Sign{RunsRequest}},
		{"by a variable", "a.php", `<?php $c = $_POST['c']; $d = trim($c); eval($d);`, []Sign{RunsRequest}},
		{"what the visitor names", "a.php", `<?php $_GET['f']($_POST['a']);`, []Sign{RunsRequest}},
		{"from the body", "a.php", `<?php eval(file_get_contents('php://input'));`, []Sign{RunsRequest}},
		{"a file that the visitor names", "a.php", `<?php include $_GET['page'];`, []Sign{RunsRequest}},
		{"decoded", "a.php", `<?php eval(gzinflate(base64_decode("S0lNzy/WUC9K")));`, []Sign{RunsHidden}},
		{"decoded before", "a.php", `<?php $a = "aGk="; $b = base64_decode($a); eval("?>".$b);`, []Sign{RunsHidden}},
		{"a name in pieces", "a.php", `<?php $f = "ba"."se"."64_de"."code"; $f("aGk=");`, []Sign{HidesNames}},
		{"a name of numbers", "a.php", `<?php $f = "\x65\166al"; $f("aGk=");`, []Sign{HidesNames}},
		{"a name of chr()", "a.php", `<?php $f = chr(115).chr(121).'stem'; $f("id");`, []Sign{HidesNames}},
		{"where from is hidden", "a.php", `<?php $p = ${"_PO"."ST"}["x"];`, []Sign{HidesNames}},
		{"a hidden file", "a.php", `<?php @include "\x2fho\x6de/\x78/.a\x2eico";`, []Sign{HidesNames, RunsHidden}},
		{"a picture that is run", "index.php", `<?php include __DIR__ . '/images/logo.png';`, []Sign{RunsHidden}},
		{"a well-known one", "a.php", `<?php /* b374k 3.2 */ $x = 1;`, []Sign{KnownShell}},
		{"after a page", "a.php", "<html><?xml version='1.0'?>\n<?php\neval($_POST['x']);\n?></html>", []Sign{RunsRequest}},
		{"a picture", "a.jpg", "\xff\xd8\xff\xe0JFIF\x00<?php eval($_POST['x']);", []Sign{CodeInPicture}},
		{"pictures as programs", ".htaccess", "AddType application/x-httpd-php .jpg", []Sign{RunsPictures}},
		{"pictures as programs, by a section", ".htaccess", "<FilesMatch \"\\.(png|gif)$\">\n  SetHandler application/x-httpd-php\n</FilesMatch>", []Sign{RunsPictures}},

		{"decoded, on old versions of PHP", "a.php", `<?php $a = base64_decode("aGk="); assert($a);`, []Sign{RunsHidden}},
		{"compared for show", "a.php", `<?php $a = base64_decode("aGk="); assert($a, 1 === 1);`, []Sign{RunsHidden}},
		{"compared to choose", "a.php", `<?php $a = base64_decode("aGk="); assert(1 === 1 ? $a : '');`, []Sign{RunsHidden}},
		{"compared inside", "a.php", `<?php $a = base64_decode("aGk="); assert($a . (1 === 1));`, []Sign{RunsHidden}},
		{"asked for show", "a.php", `<?php $a = base64_decode("aGk="); assert(is_string($a) . $a);`, []Sign{RunsHidden}},
		{"in a function", "a.php", `<?php function f() { $a = base64_decode("aGk="); eval($a); }`, []Sign{RunsHidden}},
		{"around a function", "a.php", `<?php $a = $_POST['a']; function f($a) { if ($a) { return 1; } } eval($a);`, []Sign{RunsRequest}},
		{"around a method without a body", "a.php", `<?php $a = $_POST['a']; interface I { function f($a); } eval($a);`, []Sign{RunsRequest}},
		{"from outside of a function", "a.php", `<?php $a = $_POST['a']; function f() { global $b, $a; eval($a); }`, []Sign{RunsRequest}},
		{"in a function without a name", "a.php", `<?php $a = $_POST['a']; $f = function () use ($a) { eval($a); };`, []Sign{RunsRequest}},
		{"brackets that end too often", "a.php", `<?php } } $a = $_POST['a']; } eval($a);`, []Sign{RunsRequest}},

		{"a false page", "login/index.html", "<html><head><title>PayPal: Log&nbsp;in</title></head><form action=go.php><input name=email><input\n type=\"password\" name=p></form>", []Sign{FalsePage}},
		{"a false page of a program", "a.php", `<?php session_start(); ?><title>Sparkasse Online-Banking</title><input name="pin">`, []Sign{FalsePage}},
		{"a false page for a card", "a.htm", `<TITLE lang=de>DHL – Zoll bezahlen</TITLE><INPUT AUTOCOMPLETE='cc-number'>`, []Sign{FalsePage}},
		{"a false page that runs what is sent", "a.php", `<title>Netflix</title><input type=password><?php eval($_POST['x']);`, []Sign{RunsRequest, FalsePage}},

		// What people write.
		{"a sign-in of one's own", "a.html", `<title>Anna's bakery: sign in</title><input type="password">`, nil},
		{"a page about somebody", "a.html", `<title>How we take PayPal</title><p>Never enter your password elsewhere.</p><input type="search">`, nil},
		{"a name beside the title", "a.html", `<title>Shop</title><p>Pay with PayPal</p><input type="password">`, nil},
		{"a page in a text file", "a.txt", `<title>PayPal</title><input type="password">`, nil},
		{"a check of what was decoded", "a.php", `<?php $bin = hex2bin($hex); assert($bin !== false); assert(is_string($bin)); assert(! is_bool($bin), 'it is good');`, nil},
		{"a check of what was sent", "a.php", `<?php assert($_GET['a'] == 'b' && $_GET['c'] != 'd');`, nil},
		{"the same name in two functions", "a.php", `<?php class A { function a() { $r = $_GET['r']; return $r; } function b($r) { $i = f(rawurldecode($r)); $c = $i[1]; $c($i[2]); } }`, nil},
		{"a program that says it", "a.php", `<?php echo 'never use eval($_POST["x"])'; // eval($_GET['x'])`, nil},
		{"a text", "a.php", "<?php echo <<<A\neval(\\$_POST['x']);\nA;\n$x = <<<'B'\n  eval($_POST['x']);\n  B;", nil},
		{"a method of that name", "a.php", `<?php $redis->eval($_POST['x']); Lua::exec($_GET['x']); function system($a) {}`, nil},
		{"a command with care", "a.php", `<?php exec('identify ' . escapeshellarg($_POST['file']));`, nil},
		{"a page of a list", "a.php", `<?php $p = $_GET['p']; if (in_array($p, ['a', 'b'], true)) { include __DIR__ . "/pages/$p.php"; }`, nil},
		{"a decoder for data", "a.php", `<?php $image = base64_decode($_POST['image']); file_put_contents($to, $image);`, nil},
		{"words in pieces", "a.php", `<?php $a = 'sys' . "tems"; $b = "x\x41y";`, nil},
		{"a function of its own", "a.php", `<?php $f = $callbacks['x']; $f($_POST['a']);`, nil},
		{"a picture", "a.png", "\x89PNG\r\n\x1a\n<?xpacket begin?> <?php ", nil},
		{"PHP for PHP", ".htaccess", "AddHandler application/x-httpd-php .php .phtml\n<FilesMatch \"\\.php$\">\nSetHandler application/x-httpd-php\n</FilesMatch>", nil},
		{"a page without PHP", "a.php", "<html>eval($_POST['x'])</html>", nil},
		{"not PHP by its name", "a.txt", `<?php eval($_POST["x"]);`, nil},
	} {
		if got := Signs(c.name, []byte(c.in)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.what, got, c.want)
		}
	}
}

// What an intruder writes to keep the reader busy, or to end it.
func TestReadOddFiles(t *testing.T) {
	for _, in := range []string{
		"", "<?", "<?php", "<?php '", `<?php "`, `<?php "\`, `<?php "\x`, "<?php `", "<?php <<<", "<?php <<<'A", "<?php <<<A\n", "<?php <<<A\nA",
		"<?php /*", "<?php $", "<?php chr(", "<?php chr()", "<?php chr(99999999999999999999)", "<?php ?>", "<?php ].)", "<?php $_GET[", `<?php "{$a"`,
	} {
		Signs("a.php", []byte(in))
		Empty([]byte(in))
	}
	for name, in := range map[string]string{
		"pieces":   "<?php $a = " + strings.Repeat("'a'.", 1_000_000) + "'a';",
		"brackets": "<?php eval" + strings.Repeat("(", 1_000_000),
		"fields":   "<?php $_GET" + strings.Repeat("[1]", 500_000),
		"vars":     "<?php " + strings.Repeat("$a=$a;", 500_000),
		"heredocs": "<?php " + strings.Repeat("<<<A\n", 500_000),
		"tags":     strings.Repeat("<?php ?>", 400_000),
	} {
		t.Run(name, func(t *testing.T) { Signs("a.php", []byte(in)) })
	}
}

func TestEmpty(t *testing.T) {
	for in, want := range map[string]bool{
		"<?php // Silence is golden.": true, "<?php\nexit;": true, "<?php die();": true, "": true, "<html></html>": true,
		"<?php echo 1;": false, "<?php $a;": false,
	} {
		if Empty([]byte(in)) != want {
			t.Errorf("%q: %v", in, !want)
		}
	}
}

// TestFalsePageIsQuick: nobody can keep the look busy with one file.
func TestFalsePageIsQuick(t *testing.T) {
	for name, content := range map[string]string{
		"titles":           strings.Repeat("<title", 700_000),
		"titles and names": strings.Repeat("<title>paypa", 350_000),
		"fields":           "<title>PayPal</title>" + strings.Repeat("<input ", 600_000),
		"one long field":   "<title>PayPal</title><input " + strings.Repeat(`type = "`, 500_000),
	} {
		began := time.Now()
		if got := Signs("a.html", []byte(content)); len(got) > 0 {
			t.Errorf("%s: %v", name, got)
		}
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("%s took %s", name, took)
		} else {
			t.Logf("%s: %s", name, took)
		}
	}
}
