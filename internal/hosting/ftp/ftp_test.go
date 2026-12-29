// SPDX-License-Identifier: AGPL-3.0-only

package ftp

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

func TestFits(t *testing.T) {
	own, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ password, hash string }{
		{"correct horse battery", own},
		// From OpenSSL.
		{"Hello world!", "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"Hello world!", "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"},
		{"Winter-Morning-7", "$6$inkpflaume$woMTlE9pnaJpLbTRiKtAAbK.k.ynhTlLVN7WQ..3Hlclrdt/uh.7WjTYKcDTIE4dVI7T.7EFpWqaxgaWJNu/h0"},
		{"Winter-Morning-7", "$5$inkpflaume$/57FGB/gmlNfysEtpjJjc7jYsk/yMoaZw1dcMsK06lD"},
	} {
		if !Fits(c.hash, c.password) {
			t.Errorf("%s does not fit %s", c.password, c.hash)
		}
		if Fits(c.hash, c.password+"x") || Fits(c.hash, "") || Fits(c.hash, strings.ToUpper(c.password)) {
			t.Errorf("another password fits %s", c.hash)
		}
	}
	// From crypt(3), with passwords and salts of all lengths that make a difference.
	f, err := os.Open("testdata/crypt.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := 0
	for in := bufio.NewScanner(f); in.Scan(); n++ {
		password, hash, _ := strings.Cut(in.Text(), "\t")
		if !Fits(hash, password) {
			t.Errorf("a password of %d bytes does not fit %s", len(password), hash)
		}
	}
	if n != 28 {
		t.Errorf("%d lines", n)
	}
}

func TestTakesHash(t *testing.T) {
	const sum = "svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	for _, bad := range []string{
		"", "!", "!!", "*", "secret", "$1$abcdefgh$DYyU7xEa4LWJqnAMbfYbn1", "$6$salt$short", "$5$salt$" + sum, "$6$" + sum,
		"$6$rounds=999999999$salt$" + sum, "$6$rounds=200001$salt$" + sum, "$6$sa lt$" + sum, "!$6$salt$" + sum, "$6$salt$" + sum + "\n",
		"$2a$31$" + strings.Repeat("a", 53), "$2a$14$" + strings.Repeat("a", 53), "$2x$10$" + strings.Repeat("a", 53), "{CRYPT}$6$salt$" + sum,
	} {
		if TakesHash(bad) || Fits(bad, "") {
			t.Errorf("%q is taken", bad)
		}
	}
	for _, good := range []string{"$6$salt$" + sum, "$6$rounds=200000$salt$" + sum, "$2y$13$" + strings.Repeat("a", 53)} {
		if !TakesHash(good) {
			t.Errorf("%q is not taken", good)
		}
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{" Designer ": "designer", "a": "a", "web-2.x_y": "web-2.x_y", "": "", "a@b": "", ".a": "", "a-": "", "ä": "", strings.Repeat("a", 33): ""} {
		if got, err := CheckName(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q becomes %q, %v", in, got, err)
		}
	}
	for login, ok := range map[string]bool{
		"designer@bakery": true, "Upload@example.com": true, "anna": true, "a.b+c@x-1.example": true,
		"": false, "@bakery": false, "a@": false, "a b@c": false, "a@b@c": false, "a\n@b": false, "a@B": false, strings.Repeat("a", 201): false,
	} {
		if err := CheckLogin(login); (err == nil) != ok {
			t.Errorf("%q: %v", login, err)
		}
	}
	for in, want := range map[string]string{"": "", "/": "", " sites/blog/ ": "sites/blog", "/public_html": "public_html", "a//b/./c": "a/b/c", "schöne Bilder": "schöne Bilder"} {
		if got, err := CheckFolder(in); err != nil || got != want {
			t.Errorf("%q becomes %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"..", "../x", "a/../b", "a/..", "a\nb", "a\x00", strings.Repeat("a", 1001), "\xff"} {
		if got, err := CheckFolder(bad); err == nil {
			t.Errorf("%q becomes %q", bad, got)
		}
	}
}

func FuzzFits(f *testing.F) {
	f.Add("$6$salt$x", "a")
	f.Add("$5$rounds=1000$salt$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5", "a")
	f.Fuzz(func(_ *testing.T, h, p string) { Fits(h, p) })
}
