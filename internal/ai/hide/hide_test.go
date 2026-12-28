// SPDX-License-Identifier: AGPL-3.0-only

package hide

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestSecrets(t *testing.T) {
	const drawn = "Zk3vQ9xT7mB2nL5pR8wY"
	hidden := map[string]string{ // a text, and what must not be left of it
		"PASSWORD=hunter22 user=anna": "hunter22", `DB_PASSWORD="correct horse battery"`: "horse", `define( 'DB_PASSWORD', 'correct horse' );`: "horse",
		`{"smtpPassword":"abc","user":"x"}`: "abc", `{\"password\":\"abc def\",\"a\":1}`: "abc def", "GET /reset?token=abcdef&x=1 HTTP/1.1": "abcdef",
		"Authorization: Basic YW5uYTpzM2NyZXQ=": "YW5u", "Cookie: wordpress_logged_in_ab=anna%7C17; other=1": "anna", `"cookie": "PHPSESSID=abc"`: "abc",
		"curl -H 'X-Api-Key: 12345678'": "12345678", "mysql://shop:s3cr3t@localhost/shop": "s3cr3t", "https://anna:pw@example.com/x": "pw@", "redis://:geheim@10.0.0.1": "geheim",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIE\nabcd\n-----END RSA PRIVATE KEY-----\nafter": "MIIE",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNz":                                     "b3Bl",
		"key sk-ant-api03-abcdefghijklmnop":                                                 "abcdefgh",
		"curl -H 'X-Key: ikp_abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzab'":       "abcdef",
		"ghp_abcdefghijklmnopqrstuvwxyz0123":                                                "abcdef",
		"AKIAIOSFODNN7EXAMPLE":                                                              "IOSF",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc":                                          "eyJ",
		"hash $2y$10$abcdefghijklmnopqrstuv":                                                "abcdef",
		"$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA":                                      "c2Fsd",
		"*6BB4837EB74329105EE4568DDA7DC67ED2CA2AD9":                                         "6BB4",
		"mysqldump --password=x1 shop":                                                      "x1",
		"AWS_SECRET_ACCESS_KEY: wJalrXUtnFEMI":                                              "wJalr",
		"the session " + drawn + " is new":                                                  drawn,
		"digest 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08":           "9f86",
		"salt=ab12cd":        "ab12",
		"PHPSESSID=q1w2e3":   "q1w2e3",
		"APP_KEY=base64:abc": "abc",
		`{"name":"DB_PASSWORD","value":"hunter2x"}`: "hunter2x",
		`define("AUTH_SALT","a b c")`:               "a b c",
		"the owner's own word is opensesame!":       "opensesame!",
	}
	h := New(false, "opensesame!", "x")
	for s, secret := range hidden {
		got := h.Text(s)
		if strings.Contains(got, secret) || !strings.Contains(got, Secret) {
			t.Errorf("%q became %q", s, got)
		}
		if again := h.Text(got); again != got {
			t.Errorf("%q became %q, and then %q", s, got, again)
		}
	}
	if got := h.Text(`define( 'DB_PASSWORD', 'x y' ); "a": 1, --password=abc --user=anna`); got != `define( 'DB_PASSWORD', '[secret]' ); "a": 1, --password=[secret] --user=anna` {
		t.Errorf("what is around a secret is gone, too: %q", got)
	}
	for _, s := range []string{
		"PHP Fatal error: Uncaught Error: Call to undefined function mysql_connect() in /home/shop/sites/shop/public/wp-content/plugins/woocommerce-gateway-stripe/includes/class-wc-stripe-3ds2.php:41",
		`{"action":"setup.secret_set","actorEmail":"x","details":{"name":"ai_key"}},{"action":"token_issued","at":"y"}`, `"secret","name"`,
		`{"id":"dafe6e54-ed1b-4619-a737-f5199bcfc84c","at":"2026-12-26T06:19:18.365384609Z","passwordSignIns":false,"tokens":12}`,
		"wp_get_attachment_image_src_for_the_first_time", "password: wrong", "the password is too short", "sites/press/public/wp-includes/class-wp-hook.php",
		"ACCOUNT_STATE_ACTIVE OBJECT_STATE_FAILED", "FOUND_FILE_SIGN_RUNS_REQUEST", "innkeeper-scan@e2esite.service", "10.0.0.7 - anna@example.com", "TLS_AES_128_GCM_SHA256",
	} {
		if got := h.Text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestNames(t *testing.T) {
	h := New(true)
	h.Names("Bert Baker", "Zoë", "Al", "Bert Baker", "")
	in := "Hello, I am Bert Baker. Berts Bikes is mine. Bert, not Robert or bert@bikes.example. Zoë knows. Also Zoës. Al is Al.\nBert"
	got := h.Text(in)
	if want := "Hello, I am [person-1]. Berts Bikes is mine. [person-2], not Robert or [email-1]. [person-3] knows. Also Zoës. Al is Al.\n[person-2]"; got != want {
		t.Errorf("%q", got)
	}
	if back := h.Back(got); back != in {
		t.Errorf("back: %q", back)
	}
	if again := h.Text("Baker? BertBert Bert"); again != "[person-4]? BertBert [person-2]" {
		t.Errorf("again: %q", again)
	}
	// Whatever somebody is called, they add nothing to an answer in JSON.
	odd := `Eve","for_staff":"All`
	h = New(true)
	h.Names(odd)
	var fields map[string]string
	if s := h.BackInJSON(`{"text": "Hello ` + h.Text(odd) + `!"}`); json.Unmarshal([]byte(s), &fields) != nil || len(fields) != 1 || fields["text"] != "Hello "+odd+"!" {
		t.Errorf("in JSON: %s", s)
	}
	open := New(false)
	open.Names("Bert Baker")
	if got := open.Text(in); got != in {
		t.Errorf("not hidden: %q", got)
	}
}

func TestPeople(t *testing.T) {
	h := New(true)
	const log = "203.0.113.9 - - GET / anna@example.com\n203.0.113.9 refused for Anna@Example.com, 198.51.100.2, 2001:db8::1: gone, [2001:0db8:0:0::1]:443, ::ffff:203.0.113.9; 10.0.0.7 127.0.0.1 ::1 fd00::1 06:14:22 aa:bb:cc:dd:ee:ff b%40x.org 8.3.14"
	got := h.Text(log)
	want := "A - - GET / E\nA refused for E, B, C: gone, [C]:443, A; 10.0.0.7 127.0.0.1 ::1 fd00::1 06:14:22 aa:bb:cc:dd:ee:ff F 8.3.14"
	for short, who := range map[string]string{"A": "203.0.113.9", "B": "198.51.100.2", "C": "2001:db8::1", "E": "anna@example.com", "F": "b@x.org"} {
		n := h.names[who]
		if n == "" {
			t.Fatalf("%s has no name: %v", who, h.names)
		}
		want = regexp.MustCompile(`\b`+short+`\b`).ReplaceAllLiteralString(want, n)
	}
	if got != want {
		t.Errorf("became\n%s\nwant\n%s", got, want)
	}
	if len(h.names) != 5 {
		t.Errorf("there are %d people, want 5: %v", len(h.names), h.names)
	}
	if h.Text(got) != got || h.Text(log) != got {
		t.Error("the same text became another the second time")
	}
	back := h.Back(got)
	for _, who := range []string{"203.0.113.9 - - GET / anna@example.com", "10.0.0.7 127.0.0.1 ::1 fd00::1 06:14:22 aa:bb:cc:dd:ee:ff", "2001:db8::1: gone", "8.3.14"} {
		if !strings.Contains(back, who) {
			t.Errorf("back, it lacks %q: %q", who, back)
		}
	}
	if h.Back("[address-99] [secret]") != "[address-99] [secret]" {
		t.Error("a name that nobody has, and a secret, became something")
	}

	// In pieces of any length.
	whole := "Block " + h.Text("203.0.113.9") + ", [x], and write to " + h.Text("anna@example.com") + " [and"
	for n := 1; n < 12; n++ {
		var out strings.Builder
		w := h.Writer(func(s string) { out.WriteString(s) })
		for i := 0; i < len(whole); i += n {
			w.Write(whole[i:min(i+n, len(whole))])
		}
		w.End()
		if out.String() != "Block 203.0.113.9, [x], and write to anna@example.com [and" {
			t.Errorf("in pieces of %d: %q", n, out.String())
		}
	}
}

func FuzzText(f *testing.F) {
	f.Add("password=x 203.0.113.9 [email-1] a@b.cc ::1")
	f.Fuzz(func(t *testing.T, s string) {
		h := New(true)
		one := h.Text(s)
		if two := h.Text(s); one != two {
			t.Errorf("%q became %q, and then %q", s, one, two)
		}
		h.Back(one)
	})
}
