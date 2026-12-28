// SPDX-License-Identifier: AGPL-3.0-only

package mysqlpass

import (
	"slices"
	"strings"
	"testing"
)

// TestCrypt has passwords of many lengths, hashed by `openssl passwd -5`.
func TestCrypt(t *testing.T) {
	for _, c := range [][3]string{
		{"Hello world!", "saltstring", "5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"},
		{strings.Repeat("q", 1), "1234567890123456", "B7C1ncBTB4j6FZdw8Hgwnl6wx1izmF5.88sS2v18i8A"},
		{strings.Repeat("q", 15), "1234567890123456", "lGa3Kb3vXF/Zcrb8E4ErNAzKJMsHfqSFG4222qc3wi0"},
		{strings.Repeat("q", 31), "1234567890123456", "af1cpyyLG/6jyjTWCZKGe/tBK4PRK.JT7bgieOTRDG1"},
		{strings.Repeat("q", 32), "1234567890123456", "Q8fNgFv1J/xd91d8qofvkxHfIdTPaoUAmB30ZzRHfs/"},
		{strings.Repeat("q", 33), "1234567890123456", "pxvP0EgFUpEQPlSiCslQQlZdq60HKzrGS6X7YpmQJ6A"},
		{strings.Repeat("q", 63), "1234567890123456", "8vc.OmTf5fHRu3M0ct7qpNBnxWdDv0HIWBKp9kPg/O5"},
		{strings.Repeat("q", 64), "1234567890123456", "VDsq75com73h3WEwDaI8LL1lNWTdmKxfbwv2pgehlAB"},
		{strings.Repeat("q", 65), "1234567890123456", "6JmaiXPsqHTXaHUrVRqPehEgI0jlbsLi43SgpaYlA0D"},
		{strings.Repeat("q", 100), "1234567890123456", "1K17zMQpAxL4DAxHlDOp.odk8WqMq6igY0TpXSKg/kD"},
		{"Winter-Morning-7", "1234567890123456", "e7pjtY5c7bJgOXxjo6wTBio2FIANnOT3Gz5hmXwUO04"},
	} {
		if got := string(crypt([]byte(c[0]), []byte(c[1]))); got != c[2] {
			t.Errorf("%s: %s, not %s", c[0], got, c[2])
		}
	}
}

func hashOf(password string) string {
	const salt = "\x01a'\\\n" + "56789012345678\x7f" // 20 bytes, some of them not text
	return Make(password, salt)
}

func TestHash(t *testing.T) {
	h, err := ParseHash(hashOf("Winter-Morning-7"))
	if err != nil {
		t.Fatal(err)
	}
	if !h.Is("Winter-Morning-7") || h.Is("winter-morning-7") || h.Is("") {
		t.Error("the hash is of another password")
	}
	old := "$5$" + string(h.salt) + "$" + string(h.digest)
	if h, err := ParseHash(old); err != nil || !h.Is("Winter-Morning-7") {
		t.Errorf("the hash of sha256_password: %v", err)
	}
	for _, bad := range []string{"", "*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19", hashOf("a")[1:], hashOf("a") + "x", "$A$009$" + hashOf("a")[7:], "$5$" + strings.Repeat("a", 64)} {
		if _, err := ParseHash(bad); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

// TestCandidates finds passwords where the usual programs keep them.
func TestCandidates(t *testing.T) {
	const user = "anna_app"
	for name, c := range map[string][2]string{
		"WordPress":  {"define( 'DB_USER', 'anna_app' );\ndefine('DB_PASSWORD', 'it\\'s #1');", "it's #1"},
		"Joomla":     {"public $user = 'anna_app';\npublic $password = 'a\"b';", `a"b`},
		"Laravel":    {"DB_USERNAME=anna_app\nDB_PASSWORD=se#cret; # mine\n", "se#cret"},
		"quoted env": {"DB_USERNAME=anna_app\nDB_PASSWORD=\"se cret\"\n", "se cret"},
		"Symfony":    {"DATABASE_URL=\"mysql://anna_app:p%40ss%2Fw@127.0.0.1:3306/anna_shop?serverVersion=8\"", "p@ss/w"},
		"JSON":       {`{"user": "anna_app", "password": "a\/b\\c"}`, `a/b\c`},
		"XML":        {"<username>anna_app</username><password>a&amp;b</password>", "a&b"},
		"YAML":       {"  username: anna_app\n  password: 12 34\n", "12 34"},
		"double":     {"$dbuser=\"anna_app\"; $dbpass=\"x\\$y\";", "x$y"},
	} {
		got := Candidates([]byte(c[0]), user)
		if !slices.Contains(got, c[1]) || slices.Contains(got, user) {
			t.Errorf("%s: no %q in %q", name, c[1], got)
		}
	}
	if got := Candidates([]byte("'secret'"), user); got != nil {
		t.Errorf("a file without the user has %q", got)
	}
	// The nearest come first, and there are not too many.
	far := strings.Repeat("$x = 'word%';\n", 1)
	var b strings.Builder
	for i := range 2000 {
		b.WriteString(strings.Replace(far, "%", strings.Repeat("a", i%90)+string(rune('a'+i%26)), 1))
	}
	b.WriteString("$u = 'anna_app'; $p = 'the one';")
	if got := Candidates([]byte(b.String()), user); len(got) > maxCandidates || slices.Index(got, "the one") > 5 {
		t.Errorf("%d texts, and the password is number %d", len(got), slices.Index(got, "the one"))
	}
}

func TestSettings(t *testing.T) {
	for name, want := range map[string]bool{
		"public_html/wp-config.php": true, "app/.env": true, "app/.env.local": true, ".my.cnf": true, "a/b.PHP": true, "x/config.inc": true,
		"a/photo.jpg": false, "a.php/b": false, "README": false, "": false, "a.sql": false,
	} {
		if Settings(name) != want {
			t.Errorf("Settings(%q) is %v", name, !want)
		}
	}
}

func FuzzCandidates(f *testing.F) {
	f.Add("define('DB_USER','anna_app');define('DB_PASSWORD','x');")
	f.Fuzz(func(t *testing.T, in string) {
		if len(Candidates([]byte(in), "anna_app")) > maxCandidates {
			t.Error("too many")
		}
	})
}

func BenchmarkIs(b *testing.B) {
	h, err := ParseHash(hashOf("a"))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		h.Is("Winter-Morning-7")
	}
}
