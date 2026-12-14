// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeArchive writes a small cPanel archive for the account jdoe and
// returns its path.
func writeArchive(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: "cpmove-jdoe/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cp/jdoe", "userdata/main", "userdata/example.com", "proftpdpasswd", "homedir/public_html/index.php", "logs/x"} {
		body, ok := files[name]
		if !ok {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: "cpmove-jdoe/" + name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "cpmove-jdoe.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

var jdoe = map[string]string{
	"cp/jdoe":                       "USER=jdoe\nDNS=example.com\nPLAN=default\nSTARTDATE=1600000000\n",
	"userdata/main":                 "main_domain: example.com\n",
	"userdata/example.com":          "documentroot: /home/jdoe/public_html\nphpversion: ea-php82\nserveralias: www.example.com\n",
	"proftpdpasswd":                 "jdoe:$6$salt$secrethash:1001:1001::/home/jdoe:/bin/ftpsh\n",
	"homedir/public_html/index.php": "<?php echo 1;\n",
	"logs/x":                        "log",
}

func TestCpmoveInspect(t *testing.T) {
	p := writeArchive(t, jdoe)
	code, out, errOut := run(t, "cpmove", "inspect", p)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"cpmove-jdoe, gzip",
		"jdoe, plan default, home /home/jdoe, created 2020-09-13",
		"example.com  main  public_html  ea-php82  aliases www.example.com",
		"1 login\n",
		"1 file, 0 directories, 14 B",
		"Items: ignore",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "secrethash") {
		t.Errorf("the report shows a password hash:\n%s", out)
	}
}

func TestCpmoveInspectJSON(t *testing.T) {
	p := writeArchive(t, jdoe)
	code, out, errOut := run(t, "cpmove", "inspect", "-json", p)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	var m struct {
		Account struct{ User string }
		FTP     []struct {
			Login          string
			PasswordScheme string `json:"password_scheme"`
		}
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if m.Account.User != "jdoe" || len(m.FTP) != 1 || m.FTP[0].PasswordScheme != "sha512-crypt" {
		t.Errorf("decoded %+v", m)
	}
}

func TestCpmoveInspectErrors(t *testing.T) {
	noAccount := writeArchive(t, map[string]string{"logs/x": "log"})
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no subcommand", []string{"cpmove"}, 2, "ik cpmove inspect"},
		{"no file", []string{"cpmove", "inspect"}, 2, "ik cpmove inspect"},
		{"missing file", []string{"cpmove", "inspect", filepath.Join(t.TempDir(), "none.tar.gz")}, 1, "no such file"},
		{"not an archive", []string{"cpmove", "inspect", noAccount}, 1, "no account file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, _, errOut := run(t, c.args...)
			if code != c.code || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, stderr %q; want %d and %q", code, errOut, c.code, c.want)
			}
		})
	}
}
